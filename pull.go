package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"
)

const defaultRemoteName = "origin"

type pullStatus string

const (
	pullQueued    pullStatus = "queued"
	pullRunning   pullStatus = "pulling"
	pullSucceeded pullStatus = "pulled"
	pullSkipped   pullStatus = "skipped"
	pullFailed    pullStatus = "errored"
	pullCanceled  pullStatus = "canceled"
)

var (
	ErrNoRemoteFound    = errors.New("no remote found")
	ErrNoUpstreamBranch = errors.New("no upstream branch found")
	ErrSomeReposFailed  = errors.New("one or more repositories failed to pull")
	errInvalidThreads   = errors.New("threads must be greater than zero")
	errPullTerminal     = errors.New("pull requires an interactive terminal")
	errPullArguments    = errors.New("pull expects at most one directory")
)

type pullResult struct {
	status  pullStatus
	branch  string
	remote  string
	detail  string
	elapsed time.Duration
}

// pullRepo captures its own transcript so concurrent Git commands never write over the UI.
// Env carries askpass settings so Git and ssh prompt through the TUI, not the terminal.
func pullRepo(ctx context.Context, dir string, env ...string) pullResult {
	started := time.Now()

	var transcript commandBuffer

	result := pullResult{status: pullFailed}

	run := func(args ...string) (string, error) {
		_, _ = fmt.Fprintf(&transcript, "$ git %s\n", strings.Join(args, " "))
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir

		cmd.Env = append(
			gitCheckoutEnv(cmd.Environ()),
			"GIT_TERMINAL_PROMPT=0",
			"GCM_INTERACTIVE=never",
			askpassRepoEnv+"="+dir,
		)
		cmd.Env = append(cmd.Env, env...)
		cmd.WaitDelay = time.Second
		detachGitProcess(cmd)

		// Only stdout contains the records consumed by the preflight checks.
		var stdout, stderr commandBuffer

		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()

		// Git names may contain Unicode whitespace; remove only the record terminator.
		output := strings.TrimSuffix(stdout.String(), "\n")
		for _, text := range []string{strings.TrimSuffix(stderr.String(), "\n"), output} {
			if text != "" {
				_, _ = fmt.Fprintln(&transcript, text)
			}
		}

		if err != nil {
			return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}

		return output, nil
	}
	result.detail = pullRepository(&result, run)

	result.elapsed = time.Since(started)
	if transcript.Len() == commandOutputLimit {
		result.detail = "[output truncated]\n" + result.detail
	}

	result.detail = transcript.String() + result.detail
	if ctx.Err() != nil {
		result.status = pullCanceled
	}

	return result
}

func pullRepository(result *pullResult, run func(...string) (string, error)) string {
	output, err := run("remote")
	if err != nil {
		return err.Error()
	}

	remotes := strings.Split(output, "\n")

	result.remote = remotes[0]
	if slices.Contains(remotes, defaultRemoteName) {
		result.remote = defaultRemoteName
	}

	result.branch, err = run("symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			result.status = pullSkipped

			return "Skipped: repository has a detached HEAD."
		}

		return err.Error()
	}

	result.branch = strings.TrimPrefix(result.branch, "refs/heads/")

	output, err = run("status", "--porcelain", "--untracked-files=all", "--ignored=no")
	if err != nil {
		return err.Error()
	}

	if output != "" {
		result.status = pullSkipped

		return "Skipped: repository has local changes or untracked files."
	}

	if result.remote == "" {
		return ErrNoRemoteFound.Error()
	}

	branch, err := remoteDefaultBranch(result.remote, run)
	if err != nil {
		return err.Error()
	}

	if result.branch != branch {
		result.status = pullSkipped

		return fmt.Sprintf(
			"Skipped: branch %s is not the default branch %s.",
			result.branch,
			branch,
		)
	}

	return pullDefaultBranch(result, branch, run)
}

func remoteDefaultBranch(remote string, run func(...string) (string, error)) (string, error) {
	output, err := run("ls-remote", "--symref", "--", remote, "HEAD")
	if err != nil {
		return "", err
	}

	for line := range strings.SplitSeq(output, "\n") {
		ref, name, _ := strings.Cut(line, "\t")
		if name != "HEAD" {
			continue
		}

		if branch, ok := strings.CutPrefix(ref, "ref: refs/heads/"); ok && branch != "" {
			return branch, nil
		}
	}

	return "", ErrNoUpstreamBranch
}

func pullDefaultBranch(
	result *pullResult,
	branch string,
	run func(...string) (string, error),
) string {
	upstream, err := run(
		"for-each-ref",
		"--format=%(upstream:remotename) %(upstream:remoteref)",
		"refs/heads/"+result.branch,
	)
	if err != nil {
		return err.Error()
	}

	// With no upstream, for-each-ref still emits the format's separator space.
	if upstream == "" || upstream == " " {
		return ErrNoUpstreamBranch.Error()
	}

	if upstream != result.remote+" refs/heads/"+branch {
		result.status = pullSkipped

		return fmt.Sprintf(
			"Skipped: upstream %s does not match default branch %s/%s.",
			upstream,
			result.remote,
			branch,
		)
	}

	_, err = run("pull", "--", result.remote, "refs/heads/"+branch)
	if err != nil {
		return err.Error()
	}

	result.status = pullSucceeded

	return "Pull completed."
}

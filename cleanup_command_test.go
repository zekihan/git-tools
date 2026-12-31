package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanupDiscoveryReportsUnavailableGit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())

	got, err := cleanupDefaultDir(t.Context(), dir)
	if got != "" || !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("missing Git selected default directory %q, error = %v", got, err)
	}

	entries, err := loadCleanupEntries(t.Context(), dir)
	if len(entries) != 0 || !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("missing Git returned entries %v, error = %v", entries, err)
	}
}

func TestCleanupDefaultDirReportsCanceledDiscovery(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	got, err := cleanupDefaultDir(ctx, t.TempDir())
	if got != "" || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled discovery selected %q, error = %v", got, err)
	}
}

func TestCleanupDiscoveryReportsMissingGitDirectory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := cleanupTestRepo(t)
	metadata := filepath.Join(t.TempDir(), "metadata")
	cleanupTestGit(t, repo, "init", "--separate-git-dir", metadata)

	err := os.Rename(metadata, metadata+"-moved")
	if err != nil {
		t.Fatal(err)
	}

	got, err := cleanupDefaultDir(t.Context(), repo)
	if got != "" || err == nil || !strings.Contains(err.Error(), "rev-parse") {
		t.Errorf("unavailable checkout selected %q, error = %v", got, err)
	}
}

func TestCleanupIgnoresInheritedCommonDirectory(t *testing.T) {
	repo := cleanupTestRepo(t)
	unrelated := cleanupTestRepo(t)
	cleanupTestGit(t, unrelated, "commit", "--allow-empty", "-m", "Unrelated fixture")
	cleanupTestGit(t, unrelated, "update-ref", "refs/remotes/origin/main", "HEAD")
	cleanupTestGit(t, repo, "branch", "feature")
	cleanupTestGit(t, unrelated, "branch", "feature")

	if !t.Run("cleanup", func(t *testing.T) {
		t.Setenv("GIT_COMMON_DIR", filepath.Join(unrelated, ".git"))

		entries, err := loadCleanupEntries(t.Context(), repo)
		if err != nil || len(entries) != 2 || entries[1].branch != "feature" {
			t.Fatalf("expected feature candidate, got %+v, %v", entries, err)
		}

		err = cleanupDelete(t.Context(), entries[1], false, nil)
		if err != nil {
			t.Fatal(err)
		}
	}) {
		return
	}

	selected := cleanupTestGit(t, repo, "branch", "--list", "feature")

	other := cleanupTestGit(t, unrelated, "branch", "--list", "feature")
	if selected != "" || other == "" {
		t.Fatalf("feature after cleanup: selected repo %q, unrelated repo %q", selected, other)
	}
}

func TestCleanupBrokenRefWarningDoesNotCreateCandidates(t *testing.T) {
	for _, test := range []struct {
		name  string
		extra bool
		count int
	}{
		{name: "main-only", count: 1},
		{name: "with-feature", extra: true, count: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := cleanupTestRepo(t)
			if test.extra {
				cleanupTestGit(t, repo, "branch", "feature")
			}
			// Git warns on stderr and succeeds when an unrelated loose ref is broken.
			err := os.WriteFile(
				filepath.Join(repo, ".git", "refs", "heads", "broken"),
				[]byte("broken\n"),
				0o600,
			)
			if err != nil {
				t.Fatal(err)
			}

			candidates, err := cleanupRepoHasCandidates(t.Context(), repo)
			if err != nil || candidates != test.extra {
				t.Fatalf("candidates = %v, want %v; error = %v", candidates, test.extra, err)
			}

			entries, err := cleanupEntriesForRepo(t.Context(), repo)
			if err != nil {
				t.Fatal(err)
			}

			if len(entries) != test.count {
				t.Fatalf("want %d real entries, got %+v", test.count, entries)
			}

			if test.extra {
				err = cleanupDelete(t.Context(), cleanupTestEntry(t, repo, "feature"), false, nil)
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestCleanupGitPreservesFailureDiagnostics(t *testing.T) {
	repo := cleanupTestRepo(t)
	output, err := cleanupGit(
		t.Context(),
		repo,
		"worktree",
		"remove",
		"--",
		filepath.Join(repo, "missing"),
	)

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() == 0 {
		t.Fatalf("want wrapped Git exit error, got %v", err)
	}

	if output != "" || !strings.Contains(err.Error(), "not a working tree") {
		t.Fatalf("output = %q, error = %v", output, err)
	}
}

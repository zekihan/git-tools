package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestScanDirectoryPreservesLiteralPath(t *testing.T) {
	root := t.TempDir()
	plain := filepath.Join(root, "team")
	literal := plain + "$ARCHIVE"

	for _, dir := range []string{plain, literal} {
		err := os.Mkdir(dir, 0o700)
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("ARCHIVE", "")
	t.Setenv("CHECKOUTS", root)

	got, err := resolveScanDirectory(literal)
	if err != nil || got != literal {
		t.Errorf("literal directory = %q, %v; want %q", got, err, literal)
	}

	got, err = resolveScanDirectory(filepath.Join("$CHECKOUTS", "team"))
	if err != nil || got != plain {
		t.Errorf("expanded directory = %q, %v; want %q", got, err, plain)
	}

	for _, arg := range []string{"", "$ARCHIVE", plain + "${ARCHIVE}"} {
		got, err = resolveScanDirectory(arg)
		if err == nil || got != "" {
			t.Errorf("empty directory or variable %q resolved to %q, %v", arg, got, err)
		}
	}
}

func TestPullRequiresHomeForDefaultDirectory(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")

	input, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()

	previous := os.Stdin
	os.Stdin = input

	t.Cleanup(func() { os.Stdin = previous })

	var stderr bytes.Buffer

	if code := run([]string{"pull"}, io.Discard, &stderr); code == 0 ||
		!strings.Contains(stderr.String(), "home directory") {
		t.Errorf("default pull with no home: exit %d, stderr = %q", code, stderr.String())
	}
}

func TestDiscoverNestedRepositoriesConsistently(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	nested := filepath.Join(parent, "nested")

	linked := filepath.Join(parent, "linked")
	for _, dir := range []string{filepath.Join(parent, ".git", "hidden", ".git"), filepath.Join(nested, ".git"), linked} {
		err := os.MkdirAll(dir, 0o700)
		if err != nil {
			t.Fatal(err)
		}
	}

	err := os.WriteFile(
		filepath.Join(linked, ".git"),
		[]byte("gitdir: ../.git/worktrees/linked\n"),
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}

	err = os.Symlink(parent, filepath.Join(nested, "loop"))
	if err != nil {
		t.Fatal(err)
	}

	want := []string{parent, linked, nested}
	for _, start := range []string{root, parent} {
		got, err := findGitRepos(t.Context(), start)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("scan %s = %v, %v; want %v", start, got, err, want)
		}
	}
}

func TestDiscoverRepositoryWithSymlinkedGitDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink fixture requires Windows symlink privileges")
	}

	root := t.TempDir()
	repo := filepath.Join(root, "checkout")
	cleanupTestGit(t, root, "init", "-b", "main", repo)
	marker := filepath.Join(repo, ".git")
	metadata := filepath.Join(t.TempDir(), "gitdir")

	err := os.Rename(marker, metadata)
	if err != nil {
		t.Fatal(err)
	}

	err = os.Symlink(metadata, marker)
	if err != nil {
		t.Fatal(err)
	}

	if inside := cleanupTestGit(t, repo, "rev-parse", "--is-inside-work-tree"); inside != "true" {
		t.Fatalf("Git did not recognize the checkout: %q", inside)
	}

	for _, start := range []string{root, repo} {
		got, err := findGitRepos(t.Context(), start)
		if err != nil || !reflect.DeepEqual(got, []string{repo}) {
			t.Errorf("scan %s = %v, %v; want [%s]", start, got, err, repo)
		}
	}
}

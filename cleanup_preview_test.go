package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanupPreviewListsIgnoredFiles(t *testing.T) {
	repo := cleanupTestRepo(t)
	path := filepath.Join(t.TempDir(), "linked")
	cleanupTestGit(t, repo, "worktree", "add", "-b", "topic", path)
	entry := cleanupTestEntry(t, repo, "topic")

	err := os.WriteFile(
		filepath.Join(repo, ".git", "info", "exclude"),
		[]byte("build.log\n"),
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(path, "build.log"), []byte("local output\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	risks, err := cleanupRisks(t.Context(), entry, false)
	if err != nil || len(risks) != 1 {
		t.Fatalf("expected a local change warning, got %v, %v", risks, err)
	}

	preview := cleanupPreview(t.Context(), entry)
	if !strings.Contains(preview, "!! build.log") || strings.Contains(preview, "local output") {
		t.Errorf("expected the ignored path in the preview without its contents: %s", preview)
	}
}

func TestCleanupPreviewIgnoresStatusBranchHeader(t *testing.T) {
	repo := cleanupTestRepo(t)
	cleanupTestGit(t, repo, "config", "status.branch", "true")
	entry := cleanupTestEntry(t, repo, "main")

	if preview := cleanupPreview(t.Context(), entry); strings.Contains(preview, "Local changes") {
		t.Errorf("clean checkout reported local changes: %s", preview)
	}
}

func TestCleanupPreviewKeepsLocalChangesWithoutMergeBase(t *testing.T) {
	repo := cleanupTestRepo(t)
	path := filepath.Join(t.TempDir(), "linked")
	cleanupTestGit(t, repo, "worktree", "add", "--detach", path)
	cleanupTestGit(t, path, "switch", "--orphan", "docs")
	cleanupTestGit(t, path, "commit", "--allow-empty", "-m", "Start new history")

	err := os.WriteFile(filepath.Join(path, "draft.txt"), []byte("draft\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	preview := cleanupPreview(t.Context(), cleanupTestEntry(t, repo, "docs"))
	if !strings.Contains(preview, "diff unavailable") ||
		!strings.Contains(preview, "?? draft.txt") {
		t.Errorf("expected both the committed diff error and local status: %s", preview)
	}
}

func TestCleanupDiffTruncationBoundary(t *testing.T) {
	repo := cleanupTestRepo(t)

	for _, size := range []int{commandOutputLimit, commandOutputLimit + 1} {
		data := []byte(strings.Repeat("x", size))

		err := os.WriteFile(filepath.Join(repo, "file.txt"), data, 0o600)
		if err != nil {
			t.Fatal(err)
		}

		blob := cleanupTestGit(t, repo, "hash-object", "-w", "file.txt")

		output, err := cleanupDiff(t.Context(), repo, "cat-file", "blob", blob)
		if err != nil {
			t.Fatal(err)
		}

		if got := strings.Contains(
			output,
			"[preview truncated]",
		); got != (size > commandOutputLimit) {
			t.Errorf("%d bytes: preview truncation marker = %v", size, got)
		}
	}
}

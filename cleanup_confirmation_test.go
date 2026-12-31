package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestCleanupConfirmationIdentifiesMarkedBranch(t *testing.T) {
	first := cleanupEntry{repo: "/repos/one", scope: "/repos", branch: "topic", head: "abc123"}
	second := first
	second.repo = "/repos/two"
	model := cleanupModel{
		entries: []cleanupEntry{first, second}, cursor: 1,
		selected: map[cleanupEntry]bool{first: true},
		width:    tuiInitialWidth, height: tuiInitialHeight,
	}
	updated, _ := model.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})

	action := cleanupTestModel(t, updated).action()
	if !strings.Contains(action, first.repo) || !strings.Contains(action, "delete branch topic") ||
		strings.Contains(action, second.repo) {
		t.Errorf("cannot identify marked branch in confirmation: %q", action)
	}
}

func TestCleanupConfirmationDescribesDetachedWorktree(t *testing.T) {
	repo := cleanupTestRepo(t)
	path := filepath.Join(t.TempDir(), "linked")
	cleanupTestGit(t, repo, "worktree", "add", "--detach", path)
	entry := cleanupTestEntry(t, repo, "")

	for _, both := range []bool{false, true} {
		model := cleanupModel{pending: entry, both: both}

		action := model.action()
		if !strings.Contains(action, entry.path) || !strings.Contains(action, "detached HEAD") ||
			strings.Contains(action, "branch") {
			t.Errorf("detached worktree confirmation (both=%v): %q", both, action)
		}
	}
}

func TestCleanupDeclinesUnavailableTargets(t *testing.T) {
	for _, entry := range []cleanupEntry{
		{repo: "/repos/one", blocked: "origin default branch unavailable"},
		{repo: "/repos/one", path: "/repos/one", branch: "main", head: "abc123", blocked: cleanupMainWorktree},
	} {
		model := cleanupModel{
			entries: []cleanupEntry{entry}, width: tuiInitialWidth, height: tuiInitialHeight,
		}
		for _, key := range []rune{'d', 'b'} {
			updated, cmd := model.Update(tea.KeyPressMsg{Code: key, Text: string(key)})

			got := cleanupTestModel(t, updated)
			if cmd != nil || got.confirm || !strings.Contains(got.notice, entry.blocked) {
				t.Errorf(
					"%q on %q: confirmation = %v, notice = %q",
					key,
					entry.blocked,
					got.confirm,
					got.notice,
				)
			}
		}
	}
}

func TestCleanupDetachedBatchIdentifiesWorktreeAtRisk(t *testing.T) {
	repo := cleanupTestRepo(t)

	root := t.TempDir()
	for _, name := range []string{"one", "two"} {
		cleanupTestGit(t, repo, "worktree", "add", "--detach", filepath.Join(root, name))
	}

	dirty, err := filepath.EvalSymlinks(filepath.Join(root, "two"))
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(dirty, "draft"), []byte("local work"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	entries, err := cleanupEntriesForRepo(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}

	model := cleanupModel{ctx: t.Context(), pendingBatch: entries[1:]}

	msg, ok := model.checkRisks()().(cleanupRiskMsg)
	if !ok || msg.err != nil || len(msg.risks) != 1 || !strings.Contains(msg.risks[0], dirty) {
		t.Fatalf("expected the dirty worktree to be identified: %v, %v", msg.risks, msg.err)
	}
}

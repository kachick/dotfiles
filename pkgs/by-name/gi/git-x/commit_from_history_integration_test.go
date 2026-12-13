//go:build integration

package main

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestCommitWithBacktickMessage(t *testing.T) {
	isolateEnv(t)
	repoDir := t.TempDir()

	runGit(t, repoDir, "init", "-b", "main")
	runGit(t, repoDir, "config", "user.name", "Tester")
	runGit(t, repoDir, "config", "user.email", "tester@example.com")
	writeTestFile(t, filepath.Join(repoDir, "notes.txt"), "before\n")
	runGit(t, repoDir, "add", ".")
	runGit(t, repoDir, "commit", "-m", "Initial commit")

	writeTestFile(t, filepath.Join(repoDir, "notes.txt"), "after\n")

	var stdout, stderr bytes.Buffer
	selected := `echo "$HOME" && nix build .#git-x`
	if err := commitWithBacktickMessage(repoDir, selected, &stdout, &stderr); err != nil {
		t.Fatalf("commitWithBacktickMessage failed: %v, stderr: %s", err, stderr.String())
	}

	gotSubject := runGit(t, repoDir, "log", "-1", "--format=%s")
	wantSubject := "`" + selected + "`"
	if gotSubject != wantSubject {
		t.Errorf("commit subject = %q, want %q", gotSubject, wantSubject)
	}

	if status := runGit(t, repoDir, "status", "--porcelain"); status != "" {
		t.Errorf("expected clean working tree after --all commit, got %q", status)
	}
}

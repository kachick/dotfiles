//go:build integration

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunGet_LocalCloneAndRepeatRun(t *testing.T) {
	isolateEnv(t)

	repoRoot := t.TempDir()
	t.Setenv("GIT_X_ROOT", repoRoot)

	seedDir := setupInitSeedRepo(t, "trunk", true)
	missingSeed := filepath.Join(t.TempDir(), "missing")

	cfgPath := filepath.Join(t.TempDir(), "gitconfig")
	cfgContent := fmt.Sprintf(`[git-x]
	user = kachick
[url %q]
	insteadOf = https://github.com/kachick/dotfiles.git
[url %q]
	insteadOf = https://github.com/kachick/missing.git
`, seedDir, missingSeed)
	writeTestFile(t, cfgPath, cfgContent)
	t.Setenv("GIT_CONFIG_GLOBAL", cfgPath)

	var stdout, stderr bytes.Buffer
	if err := runGet([]string{"dotfiles"}, &stdout, &stderr); err != nil {
		t.Fatalf("first runGet failed: %v, stderr: %s", err, stderr.String())
	}

	repoDir := filepath.Join(repoRoot, "github.com", "kachick", "dotfiles")
	wantWT := filepath.Join(repoDir, "trunk")
	if got := strings.TrimSpace(stdout.String()); got != wantWT {
		t.Fatalf("stdout = %q, want %q", got, wantWT)
	}

	isBare := runGit(t, repoDir, "rev-parse", "--is-bare-repository")
	if isBare != "true" {
		t.Errorf("is-bare-repository = %q, want true", isBare)
	}

	fetchSpec := runGit(t, repoDir, "config", "--get", "remote.origin.fetch")
	if fetchSpec != "+refs/heads/*:refs/remotes/origin/*" {
		t.Errorf("remote.origin.fetch = %q", fetchSpec)
	}

	if state := direnvAllowedState(t, wantWT); state == 0 {
		t.Fatalf("expected .envrc NOT to be allowed without --trust, got state=%d", state)
	}

	// Repeat run on already-cloned repository should succeed and apply --trust.
	stdout.Reset()
	stderr.Reset()
	if err := runGet([]string{"--trust", "kachick/dotfiles"}, &stdout, &stderr); err != nil {
		t.Fatalf("second runGet failed: %v, stderr: %s", err, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != wantWT {
		t.Errorf("second stdout = %q, want %q", got, wantWT)
	}
	if state := direnvAllowedState(t, wantWT); state != 0 {
		t.Fatalf("expected .envrc to be allowed with --trust, got state=%d", state)
	}

	// Failed clone should remove empty repoDir cleanly.
	stdout.Reset()
	stderr.Reset()
	if err := runGet([]string{"kachick/missing"}, &stdout, &stderr); err == nil {
		t.Fatal("expected runGet on missing remote to fail, got nil")
	}
	missingRepoDir := filepath.Join(repoRoot, "github.com", "kachick", "missing")
	if _, err := os.Stat(missingRepoDir); !os.IsNotExist(err) {
		t.Errorf("expected failed clone directory %s to be removed, stat err = %v", missingRepoDir, err)
	}
}

//go:build integration

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildCommitContext(t *testing.T) {
	got := buildCommitContext("invalid-non-existent-ref-000", "")
	if got != "Git commit message" {
		t.Errorf("expected fallback context for invalid ref, got: %q", got)
	}

	isolateEnv(t)
	repoDir := filepath.Join(t.TempDir(), "repo")
	initSeedRepo(t, repoDir, "main")

	gotHead := buildCommitContext("HEAD", repoDir)
	if !strings.HasPrefix(gotHead, "Git commit message") {
		t.Errorf("expected context to start with 'Git commit message', got: %q", gotHead)
	}
}

func TestRunShow_PlaceholderAndPlain(t *testing.T) {
	isolateEnv(t)
	repoDir := filepath.Join(t.TempDir(), "repo")
	initSeedRepo(t, repoDir, "main")

	var stdout, stderr bytes.Buffer
	if err := runShow([]string{"--ja", "--placeholder", "翻訳待機中...", "HEAD"}, repoDir, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("runShow --ja --placeholder failed: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "<ja>") || !strings.Contains(out, "翻訳待機中...") || !strings.Contains(out, "</ja>") {
		t.Errorf("expected placeholder in output, got: %s", out)
	}

	stdout.Reset()
	stderr.Reset()
	if err := runShow([]string{"--stat", "HEAD"}, repoDir, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("runShow plain failed: %v", err)
	}
	if strings.Contains(stdout.String(), "<ja>") || !strings.Contains(stdout.String(), "Initial commit") {
		t.Errorf("unexpected plain show output:\n%s", stdout.String())
	}
}

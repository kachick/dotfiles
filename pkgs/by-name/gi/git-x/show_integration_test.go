//go:build integration

package main

import (
	"bytes"
	"os"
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

func TestRunShow_SkipsFailingTextconv(t *testing.T) {
	isolateEnv(t)
	repoDir := filepath.Join(t.TempDir(), "passage-store")
	initSeedRepo(t, repoDir, "main")

	// Mirror passage git init: `*.age diff=age` with binary=true and a textconv
	// command that fails non-interactively (e.g. hardware token touch required).
	runGit(t, repoDir, "config", "--local", "diff.age.binary", "true")
	runGit(t, repoDir, "config", "--local", "diff.age.textconv", "false")

	if err := os.WriteFile(filepath.Join(repoDir, ".gitattributes"), []byte("*.age diff=age\n"), 0o600); err != nil {
		t.Fatalf("write .gitattributes: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "secret.age"), []byte{0x00, 0x01, 0x02, 0xff}, 0o600); err != nil {
		t.Fatalf("write secret.age: %v", err)
	}
	runGit(t, repoDir, "add", ".gitattributes", "secret.age")
	runGit(t, repoDir, "commit", "-m", "Add encrypted secret")
	runGit(t, repoDir, "tag", "v1")

	var stdout, stderr bytes.Buffer
	if err := runShow([]string{"--ja", "--placeholder", "翻訳待機中...", "HEAD"}, repoDir, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("runShow --ja failed on repo with failing textconv: %v (stderr=%q)", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Binary files") {
		t.Errorf("expected binary diff notice in runShow --ja output, got:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := renderPlainCommitInDir(repoDir, "HEAD", &stdout, &stderr); err != nil {
		t.Fatalf("renderPlainCommitInDir failed on repo with failing textconv: %v (stderr=%q)", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Binary files") {
		t.Errorf("expected binary diff notice in plain commit preview, got:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := renderTagPreview(repoDir, "v1", &stdout, &stderr); err != nil {
		t.Fatalf("renderTagPreview failed on repo with failing textconv: %v (stderr=%q)", err, stderr.String())
	}

	// Explicit --textconv overrides the default --no-textconv and surfaces git's stderr on failure.
	stdout.Reset()
	stderr.Reset()
	err := runShow([]string{"--ja", "--placeholder", "翻訳待機中...", "--textconv", "HEAD"}, repoDir, strings.NewReader(""), &stdout, &stderr)
	if err == nil {
		t.Fatal("expected runShow --ja --textconv to fail when textconv exits non-zero")
	}
	if !strings.Contains(err.Error(), "fatal:") {
		t.Errorf("expected git stderr in error message, got: %v", err)
	}
}

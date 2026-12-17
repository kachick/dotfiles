//go:build integration

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBuildInjectedArgsInWorktree(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	settingsDir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(settingsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settingsDir, "settings.json"), []byte(`{"permissions":{"allow":["command(git)"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	normal := filepath.Join(tmp, "normal")
	if err := os.MkdirAll(normal, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit("-C", normal, "init", "-q", "-b", "main")
	runGit("-C", normal, "commit", "--allow-empty", "-m", "init", "-q")

	t.Chdir(normal)
	gotNormal := buildInjectedArgs([]string{"--mode=auto"}, home)
	if !reflect.DeepEqual(gotNormal, []string{"--mode=auto"}) {
		t.Fatalf("normal repo args = %v, want [--mode=auto]", gotNormal)
	}

	bareGit := filepath.Join(tmp, "bare", ".git")
	if err := os.MkdirAll(filepath.Dir(bareGit), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit("init", "--bare", "-q", bareGit)
	runGit("--git-dir="+bareGit, "symbolic-ref", "HEAD", "refs/heads/main")
	runGit("-C", normal, "push", "-q", bareGit, "main")
	wtMain := filepath.Join(tmp, "bare", "main")
	runGit("--git-dir="+bareGit, "worktree", "add", "-q", wtMain, "main")

	t.Chdir(wtMain)
	gotWT := buildInjectedArgs([]string{"--mode=auto"}, home)
	if len(gotWT) != 3 || gotWT[0] != "--settings" || gotWT[2] != "--mode=auto" {
		t.Fatalf("worktree args = %v, want [--settings <json> --mode=auto]", gotWT)
	}

	// Untrusted repository crafting .git/commondir pointing at an arbitrary host directory must not get read_file permission.
	secretDir := filepath.Join(tmp, "secret")
	if err := os.MkdirAll(secretDir, 0o755); err != nil {
		t.Fatal(err)
	}
	evilRepo := filepath.Join(tmp, "evil")
	evilGitDir := filepath.Join(evilRepo, ".git")
	if err := os.MkdirAll(evilGitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit("-C", evilRepo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(evilGitDir, "commondir"), []byte(secretDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Chdir(evilRepo)
	gotEvil := buildInjectedArgs([]string{"--mode=auto"}, home)
	if !reflect.DeepEqual(gotEvil, []string{"--mode=auto"}) {
		t.Fatalf("crafted commondir must not inject --settings, got: %v", gotEvil)
	}
}

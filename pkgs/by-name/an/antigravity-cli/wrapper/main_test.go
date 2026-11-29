package main

import (
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestShouldSkipInject(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "no args", args: nil, want: false},
		{name: "mode flag", args: []string{"--mode=auto"}, want: false},
		{name: "explicit settings", args: []string{"--settings", "{}"}, want: true},
		{name: "explicit settings equals", args: []string{"--settings={}"}, want: true},
		{name: "help flag", args: []string{"--help"}, want: true},
		{name: "subcommand models", args: []string{"models"}, want: true},
		{name: "prompt value matching subcommand name", args: []string{"--prompt", "models"}, want: false},
		{name: "flag value before subcommand", args: []string{"--model", "flash", "mcp"}, want: true},
		{name: "double dash stops scanning", args: []string{"--", "models"}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldSkipInject(tc.args); got != tc.want {
				t.Fatalf("shouldSkipInject(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestMergeSettingsJSON(t *testing.T) {
	input := []byte(`{
		"theme": "dark",
		"permissions": {
			"allow": ["command(git)", "read_file(/nix/store)"],
			"ask": ["command(rm)"],
			"deny": ["command(sudo)"]
		}
	}`)

	merged, err := mergeSettingsJSON(input, "read_file(/repo/.git)")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var parsed struct {
		Permissions struct {
			Allow []string `json:"allow"`
			Ask   []string `json:"ask"`
			Deny  []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(merged), &parsed); err != nil {
		t.Fatalf("unmarshaling merged JSON: %v", err)
	}

	if !slices.Contains(parsed.Permissions.Allow, "read_file(/repo/.git)") {
		t.Fatalf("allow missing injected rule: %v", parsed.Permissions.Allow)
	}
	if !slices.Contains(parsed.Permissions.Allow, "read_file(/nix/store)") {
		t.Fatalf("allow missing existing rule: %v", parsed.Permissions.Allow)
	}
	if !reflect.DeepEqual(parsed.Permissions.Ask, []string{"command(rm)"}) {
		t.Fatalf("ask = %v, want [command(rm)]", parsed.Permissions.Ask)
	}
	if !reflect.DeepEqual(parsed.Permissions.Deny, []string{"command(sudo)"}) {
		t.Fatalf("deny = %v, want [command(sudo)]", parsed.Permissions.Deny)
	}
}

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
}

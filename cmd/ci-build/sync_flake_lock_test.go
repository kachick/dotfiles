package main

import (
	"bytes"
	"reflect"
	"testing"
)

func TestFilterBotPRBranches(t *testing.T) {
	input := []byte(`[
		{"headRefName": "renovate/nix", "author": {"login": "app/renovate"}, "files": [{"path": "flake.nix"}]},
		{"headRefName": "dependabot/gha", "author": {"login": "app/dependabot"}, "files": [{"path": ".github/workflows/nix.yml"}]},
		{"headRefName": "human/flake", "author": {"login": "kachick"}, "files": [{"path": "flake.nix"}]},
		{"headRefName": "dependabot/flake", "author": {"login": "app/dependabot"}, "files": [{"path": "flake.nix"}, {"path": "flake.lock"}]}
	]`)

	got, err := filterBotPRBranches(input, "flake.nix")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"renovate/nix", "dependabot/flake"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSyncFlakeLock(t *testing.T) {
	var calls [][]string
	var stdout bytes.Buffer
	branchSubjects := map[string]string{
		"renovate/done":   "Sync flake.lock",
		"renovate/update": "Update flake.nix",
	}
	currentBranch := ""

	e := botPRSyncEnv{
		stdout: &stdout,
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			if name == "gh" {
				return []byte(`[
					{"headRefName": "renovate/done", "author": {"login": "app/renovate"}, "files": [{"path": "flake.nix"}]},
					{"headRefName": "renovate/update", "author": {"login": "app/renovate"}, "files": [{"path": "flake.nix"}]}
				]`), nil
			}
			if name == "git" && len(args) > 0 && args[0] == "log" {
				return []byte(branchSubjects[currentBranch] + "\n"), nil
			}
			return nil, nil
		},
		runCmd: func(name string, args ...string) error {
			if name == "git" && len(args) >= 3 && args[0] == "switch" {
				currentBranch = args[2]
			}
			calls = append(calls, append([]string{name}, args...))
			return nil
		},
		cmdExitOK: func(name string, args ...string) bool {
			return false
		},
	}

	if err := syncFlakeLock(e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := [][]string{
		{"git", "fetch", "origin", "renovate/done"},
		{"git", "switch", "--force-create", "renovate/done", "origin/renovate/done"},
		{"git", "reset", "--hard", "HEAD"},
		{"git", "clean", "--force", "-d"},
		{"git", "fetch", "origin", "renovate/update"},
		{"git", "switch", "--force-create", "renovate/update", "origin/renovate/update"},
		{"git", "reset", "--hard", "HEAD"},
		{"git", "clean", "--force", "-d"},
		{"nix", "flake", "lock"},
		{"nix", "run", ".#dedup-flake-inputs"},
		{"git", "add", "flake.nix", "flake.lock"},
		{"git", "commit", "--message", "Sync flake.lock"},
		{"git", "push", "origin", "renovate/update"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls =\n%v\nwant =\n%v", calls, want)
	}
}

package main

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestFilterBotDprintPRBranches(t *testing.T) {
	input := []byte(`[
		{"headRefName": "renovate/dprint", "author": {"login": "app/renovate"}, "files": [{"path": "config/dprint/dprint.jsonc"}]},
		{"headRefName": "renovate/repo-only", "author": {"login": "app/renovate"}, "files": [{"path": "dprint.jsonc"}]},
		{"headRefName": "human/dprint", "author": {"login": "kachick"}, "files": [{"path": "config/dprint/dprint.jsonc"}]},
		{"headRefName": "dependabot/dprint", "author": {"login": "app/dependabot"}, "files": [{"path": "dprint.jsonc"}, {"path": "config/dprint/dprint.jsonc"}]}
	]`)

	got, err := filterBotDprintPRBranches(input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"renovate/dprint", "dependabot/dprint"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestExtractGotSRIHash(t *testing.T) {
	stderr := `error: hash mismatch in fixed-output derivation '/nix/store/xxx-dprint-global-plugin-cache-0.1.0.drv':
         specified: sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
            got:    sha256-cJO/0gJS2t5n1XOMf71tshfWaBOUikLqyj9L3IY2LBI=`

	got, ok := extractGotSRIHash(stderr)
	if !ok {
		t.Fatal("expected hash match, got false")
	}
	want := "sha256-cJO/0gJS2t5n1XOMf71tshfWaBOUikLqyj9L3IY2LBI="
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	if _, ok := extractGotSRIHash("error: non-npm plugin detected"); ok {
		t.Fatal("expected false for output without hash mismatch")
	}
}

func TestReplaceOutputHash(t *testing.T) {
	sample := "  outputHashAlgo = \"sha256\";\n  outputHashMode = \"recursive\";\n  outputHash = \"sha256-OLD=\";\n"
	got, err := replaceOutputHash(sample, "sha256-NEW=")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, `outputHash = "sha256-NEW=";`) {
		t.Fatalf("unexpected replaced content:\n%s", got)
	}

	if _, err := replaceOutputHash("no hash here", "sha256-NEW="); err == nil {
		t.Fatal("expected error when outputHash is missing")
	}
}

func TestSyncDprintCache(t *testing.T) {
	var calls [][]string
	var stdout bytes.Buffer
	branchSubjects := map[string]string{
		"renovate/done":   syncDprintCacheCommitMsg,
		"renovate/update": "Update dprint plugins",
	}
	currentBranch := ""
	writtenContent := ""

	e := syncDprintCacheEnv{
		stdout: &stdout,
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			if name == "gh" {
				return []byte(`[
					{"headRefName": "renovate/done", "author": {"login": "app/renovate"}, "files": [{"path": "config/dprint/dprint.jsonc"}]},
					{"headRefName": "renovate/update", "author": {"login": "app/renovate"}, "files": [{"path": "config/dprint/dprint.jsonc"}]}
				]`), nil
			}
			if name == "git" && len(args) > 0 && args[0] == "log" {
				return []byte(branchSubjects[currentBranch] + "\n"), nil
			}
			return nil, nil
		},
		combinedOutput: func(name string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{name}, args...))
			return []byte("got:    sha256-NEW123+/=\n"), errors.New("exit status 1")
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
		readFile: func(name string) ([]byte, error) {
			return []byte("  outputHash = \"sha256-OLD=\";\n"), nil
		},
		writeFile: func(name string, data []byte, perm os.FileMode) error {
			writtenContent = string(data)
			return nil
		},
	}

	if err := syncDprintCache(e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if writtenContent != "  outputHash = \"sha256-NEW123+/=\";\n" {
		t.Fatalf("writtenContent = %q", writtenContent)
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
		{"nix", "build", "--no-link", "--no-update-lock-file", dprintCacheFlakeAttr},
		{"nix", "build", "--no-link", "--no-update-lock-file", dprintCacheFlakeAttr, dprintCacheOfflineTestAttr},
		{"git", "add", dprintCachePackagePath},
		{"git", "commit", "--message", syncDprintCacheCommitMsg},
		{"git", "push", "origin", "renovate/update"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls =\n%v\nwant =\n%v", calls, want)
	}
}

package main

import (
	"bytes"
	"context"
	"os"
	"reflect"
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

func TestNpmPluginTarballURL(t *testing.T) {
	cases := []struct {
		spec    string
		want    string
		wantErr bool
	}{
		{
			spec: "npm:@dprint/json@0.26.0",
			want: "https://registry.npmjs.org/@dprint/json/-/json-0.26.0.tgz",
		},
		{
			spec: "npm:dprint-plugin-yaml@0.6.0",
			want: "https://registry.npmjs.org/dprint-plugin-yaml/-/dprint-plugin-yaml-0.6.0.tgz",
		},
		{
			spec:    "https://plugins.dprint.dev/json-0.19.3.wasm",
			wantErr: true,
		},
		{
			spec:    "npm:@dprint/json",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		got, err := npmPluginTarballURL(tc.spec)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("npmPluginTarballURL(%q): expected error, got %q", tc.spec, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("npmPluginTarballURL(%q): unexpected error: %v", tc.spec, err)
		}
		if got != tc.want {
			t.Fatalf("npmPluginTarballURL(%q) = %q, want %q", tc.spec, got, tc.want)
		}
	}
}

func TestSyncDprintCache(t *testing.T) {
	var calls [][]string
	var fetchedURLs []string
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
			switch name {
			case dprintGlobalConfigPath:
				return []byte("{\n  // comment\n  \"plugins\": [\"npm:@dprint/json@0.26.0\", \"npm:dprint-plugin-yaml@0.6.1\"]\n}\n"), nil
			case dprintCacheHashesPath:
				return []byte("{\n  \"npm:@dprint/json@0.26.0\": \"sha256-KEEP=\",\n  \"npm:dprint-plugin-yaml@0.6.0\": \"sha256-OLD=\"\n}\n"), nil
			default:
				return nil, os.ErrNotExist
			}
		},
		writeFile: func(name string, data []byte, perm os.FileMode) error {
			writtenContent = string(data)
			return nil
		},
		fetchSRI256: func(ctx context.Context, rawURL string) (string, error) {
			fetchedURLs = append(fetchedURLs, rawURL)
			return "sha256-NEW=", nil
		},
	}

	if err := syncDprintCache(e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantFetched := []string{"https://registry.npmjs.org/dprint-plugin-yaml/-/dprint-plugin-yaml-0.6.1.tgz"}
	if !reflect.DeepEqual(fetchedURLs, wantFetched) {
		t.Fatalf("fetchedURLs = %v, want %v", fetchedURLs, wantFetched)
	}

	wantJSON := "{\n  \"npm:@dprint/json@0.26.0\": \"sha256-KEEP=\",\n  \"npm:dprint-plugin-yaml@0.6.1\": \"sha256-NEW=\"\n}\n"
	if writtenContent != wantJSON {
		t.Fatalf("writtenContent =\n%s\nwant =\n%s", writtenContent, wantJSON)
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
		{"nix", "build", "--no-link", "--no-update-lock-file", dprintCacheFlakeAttr, dprintCacheOfflineTestAttr},
		{"git", "add", dprintCacheHashesPath},
		{"git", "commit", "--message", syncDprintCacheCommitMsg},
		{"git", "push", "origin", "renovate/update"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls =\n%v\nwant =\n%v", calls, want)
	}
}

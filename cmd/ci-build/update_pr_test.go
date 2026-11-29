package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestResolvePRBranch(t *testing.T) {
	t.Run("reuses existing matching open PR branch", func(t *testing.T) {
		outFile := filepath.Join(t.TempDir(), "gh_out")
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				return []byte(`[
					{"headRefName": "bot-update-lima-other"},
					{"headRefName": "bot-update-lima-a1b2c3"}
				]`), nil
			},
			getenv: func(k string) string {
				if k == "GITHUB_OUTPUT" {
					return outFile
				}
				return ""
			},
			randHex3: func() (string, error) {
				t.Fatal("randHex3 should not be called when existing branch matches")
				return "", nil
			},
		}

		if err := resolvePRBranch([]string{"--prefix", "bot-update-lima"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		want := "branch=bot-update-lima-a1b2c3\nhas_open_pr=true\n"
		if string(got) != want {
			t.Fatalf("GITHUB_OUTPUT = %q, want %q", string(got), want)
		}
	})

	t.Run("generates fresh branch when no open PR matches", func(t *testing.T) {
		outFile := filepath.Join(t.TempDir(), "gh_out")
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			cmdOutput: func(string, ...string) ([]byte, error) {
				return []byte(`[]`), nil
			},
			getenv: func(k string) string {
				if k == "GITHUB_OUTPUT" {
					return outFile
				}
				return ""
			},
			randHex3: func() (string, error) { return "deadbe", nil },
		}

		if err := resolvePRBranch([]string{"--prefix", "bot-update-lima"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		want := "branch=bot-update-lima-deadbe\nhas_open_pr=false\n"
		if string(got) != want {
			t.Fatalf("GITHUB_OUTPUT = %q, want %q", string(got), want)
		}
	})
}

func TestCountCommits(t *testing.T) {
	t.Run("writes count and title for 1 commit", func(t *testing.T) {
		outFile := filepath.Join(t.TempDir(), "gh_out")
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == "rev-list" {
					return []byte("1\n"), nil
				}
				return []byte("lima: 1.0 -> 1.1\n"), nil
			},
			getenv: func(k string) string {
				if k == "GITHUB_OUTPUT" {
					return outFile
				}
				return ""
			},
		}

		if err := countCommits([]string{"--base", "origin/main"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		want := "count=1\ntitle=lima: 1.0 -> 1.1\n"
		if string(got) != want {
			t.Fatalf("GITHUB_OUTPUT = %q, want %q", string(got), want)
		}
	})

	t.Run("errors when commit count exceeds 1", func(t *testing.T) {
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			cmdOutput: func(string, ...string) ([]byte, error) {
				return []byte("2\n"), nil
			},
			getenv: func(string) string { return "" },
		}

		if err := countCommits([]string{"--base", "origin/main"}, e); err == nil {
			t.Fatal("expected error for count=2, got nil")
		}
	})
}

func TestUpdatePackageStep(t *testing.T) {
	var calls [][]string
	var committedMsg string
	versionCalls := 0
	e := updatePREnv{
		stdout: &bytes.Buffer{},
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			if name == "nix" && len(args) >= 4 && strings.HasSuffix(args[3], ".version") {
				versionCalls++
				if versionCalls == 1 {
					return []byte("1.5.20"), nil
				}
				return []byte("1.5.21"), nil
			}
			if name == "nix" && len(args) >= 4 && strings.HasSuffix(args[3], ".meta.changelog") {
				return []byte("https://antigravity.google/docs/changelog?tab=cli"), nil
			}
			if name == "git" && len(args) > 0 && args[0] == "status" {
				return []byte(" M pkgs/by-name/an/antigravity-cli/package.nix\n"), nil
			}
			return nil, nil
		},
		runCmd: func(name string, args ...string) error {
			if name == "git" && len(args) == 3 && args[0] == "commit" && args[1] == "--file" {
				data, err := os.ReadFile(args[2])
				if err != nil {
					return err
				}
				committedMsg = string(data)
			}
			calls = append(calls, append([]string{name}, args...))
			return nil
		},
		getenv: func(string) string { return "" },
	}

	if err := updatePackageStep([]string{"--package", "antigravity-cli"}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(committedMsg, "antigravity-cli: 1.5.20 -> 1.5.21") || !strings.Contains(committedMsg, "Changelog: https://antigravity.google/docs/changelog?tab=cli") {
		t.Fatalf("unexpected commit message:\n%s", committedMsg)
	}
	if len(calls) != 3 || !reflect.DeepEqual(calls[0], []string{"nix", "run", "--impure", ".#antigravity-cli.passthru.updateScript"}) {
		t.Fatalf("unexpected calls: %v", calls)
	}
}

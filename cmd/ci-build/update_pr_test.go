package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestResolvePRBranch(t *testing.T) {
	t.Run("reuses existing matching open PR branch", func(t *testing.T) {
		outFile := filepath.Join(t.TempDir(), "gh_out")
		var gotArgs []string
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				gotArgs = append([]string{name}, args...)
				return []byte(`[
					{"number": 100, "headRefName": "bot-update-lima-other", "title": "lima: 0.9 -> 1.0", "isDraft": false},
					{"number": 1911, "headRefName": "bot-update-lima-a1b2c3", "title": "lima: 1.0 -> 1.1", "isDraft": true}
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
		wantArgs := []string{"gh", "pr", "list", "--author", "@me", "--state", "open", "--limit", "100", "--json", "number,headRefName,title,isDraft"}
		if !reflect.DeepEqual(gotArgs, wantArgs) {
			t.Fatalf("gh args = %v, want %v", gotArgs, wantArgs)
		}
		got, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		want := "branch=bot-update-lima-a1b2c3\nhas_open_pr=true\npr_number=1911\npr_title=lima: 1.0 -> 1.1\npr_is_draft=true\n"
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
		want := "branch=bot-update-lima-deadbe\nhas_open_pr=false\npr_number=\npr_title=\npr_is_draft=false\n"
		if string(got) != want {
			t.Fatalf("GITHUB_OUTPUT = %q, want %q", string(got), want)
		}
	})

	t.Run("fails closed when matched open PR has invalid number", func(t *testing.T) {
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			cmdOutput: func(string, ...string) ([]byte, error) {
				return []byte(`[{"headRefName": "bot-update-lima-a1b2c3", "title": "lima: 1.0 -> 1.1"}]`), nil
			},
			getenv: func(string) string { return "" },
		}

		if err := resolvePRBranch([]string{"--prefix", "bot-update-lima"}, e); err == nil {
			t.Fatal("expected error for missing PR number, got nil")
		}
	})
}

func TestSyncPR(t *testing.T) {
	t.Run("creates PR when no open PR exists", func(t *testing.T) {
		var calls [][]string
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			runCmd: func(name string, args ...string) error {
				calls = append(calls, append([]string{name}, args...))
				return nil
			},
			getenv: func(k string) string {
				switch k {
				case "PR_TITLE":
					return "antigravity-cli: 1.6.5 -> 1.6.6"
				case "PR_BODY":
					return "Updating antigravity-cli to the latest version.\n"
				default:
					return ""
				}
			},
		}

		if err := syncPR([]string{"--base", "main"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := [][]string{{
			"gh", "pr", "create",
			"--base", "main",
			"--title", "antigravity-cli: 1.6.5 -> 1.6.6",
			"--body", "Updating antigravity-cli to the latest version.\n",
		}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("updates existing PR title when version changes", func(t *testing.T) {
		var calls [][]string
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			runCmd: func(name string, args ...string) error {
				calls = append(calls, append([]string{name}, args...))
				return nil
			},
			getenv: func(k string) string {
				switch k {
				case "PR_NUMBER":
					return "1911"
				case "PR_CURRENT_TITLE":
					return "antigravity-cli: 1.6.5 -> 1.6.6"
				case "PR_TITLE":
					return "antigravity-cli: 1.6.5 -> 1.6.7"
				default:
					return ""
				}
			},
		}

		if err := syncPR([]string{"--base", "main"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := [][]string{{
			"gh", "pr", "edit", "1911",
			"--title", "antigravity-cli: 1.6.5 -> 1.6.7",
		}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("skips edit when existing PR title already matches", func(t *testing.T) {
		var out bytes.Buffer
		e := updatePREnv{
			stdout: &out,
			runCmd: func(name string, args ...string) error {
				t.Fatalf("unexpected command execution: %s %v", name, args)
				return nil
			},
			getenv: func(k string) string {
				switch k {
				case "PR_NUMBER":
					return "1911"
				case "PR_CURRENT_TITLE":
					return "antigravity-cli: 1.6.5 -> 1.6.7"
				case "PR_TITLE":
					return "antigravity-cli: 1.6.5 -> 1.6.7"
				default:
					return ""
				}
			},
		}

		if err := syncPR([]string{"--base", "main"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out.String(), "PR #1911 title is already up to date") {
			t.Fatalf("unexpected stdout: %q", out.String())
		}
	})

	t.Run("creates draft PR from body file when draft is true", func(t *testing.T) {
		bodyFile := filepath.Join(t.TempDir(), "pr-body.md")
		if err := os.WriteFile(bodyFile, []byte("Draft body\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var calls [][]string
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			runCmd: func(name string, args ...string) error {
				calls = append(calls, append([]string{name}, args...))
				return nil
			},
			getenv: func(k string) string {
				switch k {
				case "PR_TITLE":
					return "leaf-markdown-viewer: 1.29.4 -> 1.29.5"
				case "PR_BODY_FILE":
					return bodyFile
				case "PR_DRAFT":
					return "true"
				default:
					return ""
				}
			},
		}

		if err := syncPR([]string{"--base", "main"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := [][]string{{
			"gh", "pr", "create",
			"--base", "main",
			"--title", "leaf-markdown-viewer: 1.29.4 -> 1.29.5",
			"--body", "Draft body\n",
			"--draft",
		}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("marks draft PR ready and updates body when wait ends", func(t *testing.T) {
		bodyFile := filepath.Join(t.TempDir(), "pr-body.md")
		if err := os.WriteFile(bodyFile, []byte("Ready body\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var calls [][]string
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			runCmd: func(name string, args ...string) error {
				calls = append(calls, append([]string{name}, args...))
				return nil
			},
			getenv: func(k string) string {
				switch k {
				case "PR_NUMBER":
					return "1918"
				case "PR_CURRENT_TITLE":
					return "leaf-markdown-viewer: 1.29.4 -> 1.29.5"
				case "PR_TITLE":
					return "leaf-markdown-viewer: 1.29.4 -> 1.29.5"
				case "PR_BODY_FILE":
					return bodyFile
				case "PR_CURRENT_IS_DRAFT":
					return "true"
				case "PR_DRAFT":
					return "false"
				default:
					return ""
				}
			},
		}

		if err := syncPR([]string{"--base", "main"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := [][]string{
			{"gh", "pr", "edit", "1918", "--title", "leaf-markdown-viewer: 1.29.4 -> 1.29.5", "--body", "Ready body\n"},
			{"gh", "pr", "ready", "1918"},
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("rejects invalid PR number", func(t *testing.T) {
		for _, bad := range []string{"0", "-1", "abc", " 1911"} {
			e := updatePREnv{
				stdout: &bytes.Buffer{},
				runCmd: func(name string, args ...string) error {
					t.Fatalf("unexpected command execution for %q", bad)
					return nil
				},
				getenv: func(k string) string {
					switch k {
					case "PR_NUMBER":
						return bad
					case "PR_TITLE":
						return "antigravity-cli: 1.6.5 -> 1.6.7"
					default:
						return ""
					}
				},
			}
			if err := syncPR([]string{"--base", "main"}, e); err == nil {
				t.Fatalf("expected error for PR number %q, got nil", bad)
			}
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
		want := "count=1\ntitle=lima: 1.0 -> 1.1\nneeds_push=true\n"
		if string(got) != want {
			t.Fatalf("GITHUB_OUTPUT = %q, want %q", string(got), want)
		}
	})

	t.Run("skips push when remote branch tree and draft state match", func(t *testing.T) {
		outFile := filepath.Join(t.TempDir(), "gh_out")
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == "rev-list" {
					return []byte("1\n"), nil
				}
				if len(args) >= 2 && args[0] == "rev-parse" {
					return []byte("deadbeef1234\n"), nil
				}
				if len(args) >= 3 && args[0] == "log" && args[2] == "--format=%s" {
					return []byte("leaf-markdown-viewer: 1.29.4 -> 1.29.5\n"), nil
				}
				if len(args) >= 3 && args[0] == "log" && args[2] == "--format=%B" {
					return []byte("leaf-markdown-viewer: 1.29.4 -> 1.29.5\n\nDraft-Until: 2027-01-05T05:00:00Z\n"), nil
				}
				t.Fatalf("unexpected command: %s %v", name, args)
				return nil, nil
			},
			getenv: func(k string) string {
				if k == "GITHUB_OUTPUT" {
					return outFile
				}
				return ""
			},
		}

		if err := countCommits([]string{"--base", "origin/main", "--remote-branch", "origin/bot-update-leaf-123456"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		want := "count=1\ntitle=leaf-markdown-viewer: 1.29.4 -> 1.29.5\nneeds_push=false\n"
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
	t.Run("unfree package commits immediately without Draft-Until", func(t *testing.T) {
		var calls [][]string
		var committedMsg string
		versionCalls := 0
		outFile := filepath.Join(t.TempDir(), "gh_out")
		bodyFile := filepath.Join(t.TempDir(), "pr-body.md")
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
			getenv: func(k string) string {
				if k == "GITHUB_OUTPUT" {
					return outFile
				}
				return ""
			},
			now: func() time.Time { return time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC) },
		}

		if err := updatePackageStep([]string{"--package", "antigravity-cli", "--body-file", bodyFile}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(committedMsg, "antigravity-cli: 1.5.20 -> 1.5.21") || !strings.Contains(committedMsg, "Changelog: https://antigravity.google/docs/changelog?tab=cli") {
			t.Fatalf("unexpected commit message:\n%s", committedMsg)
		}
		if hasDraftUntilTrailer(committedMsg) {
			t.Fatalf("unfree package should not have Draft-Until trailer:\n%s", committedMsg)
		}
		if len(calls) != 3 || !reflect.DeepEqual(calls[0], []string{"nix", "run", "--impure", ".#antigravity-cli.passthru.updateScript"}) {
			t.Fatalf("unexpected calls: %v", calls)
		}
		ghOut, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		if string(ghOut) != "draft=false\n" {
			t.Fatalf("GITHUB_OUTPUT = %q, want draft=false", string(ghOut))
		}
	})

	t.Run("OSS package within 3 days adds Draft-Until trailer and draft=true", func(t *testing.T) {
		var committedMsg string
		outFile := filepath.Join(t.TempDir(), "gh_out")
		bodyFile := filepath.Join(t.TempDir(), "pr-body.md")
		e := updatePREnv{
			stdout: &bytes.Buffer{},
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				if name == "git" && len(args) > 0 && args[0] == "status" {
					return []byte(" M pkgs/by-name/le/leaf-markdown-viewer/package.nix\n"), nil
				}
				if name == "nix" && len(args) >= 3 && args[0] == "eval" {
					return []byte(`{"owner":"RivoLink","repo":"leaf","tag":"1.29.5","rev":"refs/tags/1.29.5"}`), nil
				}
				if name == "gh" && len(args) == 4 && args[3] == "repos/RivoLink/leaf/releases/tags/1.29.5" {
					return []byte(`{"published_at":"2027-01-01T12:00:00Z"}`), nil
				}
				t.Fatalf("unexpected cmdOutput: %s %v", name, args)
				return nil, nil
			},
			runCmd: func(name string, args ...string) error {
				if name == "nix-update" {
					for i, a := range args {
						if a == "--write-commit-message" && i+1 < len(args) {
							return os.WriteFile(args[i+1], []byte("leaf-markdown-viewer: 1.29.4 -> 1.29.5\n"), 0o644)
						}
					}
				}
				if name == "git" && len(args) == 3 && args[0] == "commit" && args[1] == "--file" {
					data, err := os.ReadFile(args[2])
					if err != nil {
						return err
					}
					committedMsg = string(data)
				}
				return nil
			},
			getenv: func(k string) string {
				if k == "GITHUB_OUTPUT" {
					return outFile
				}
				return ""
			},
			now: func() time.Time { return time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC) },
		}

		if err := updatePackageStep([]string{"--package", "leaf-markdown-viewer", "--body-file", bodyFile}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(committedMsg, "Draft-Until: 2027-01-04T12:00:00Z") {
			t.Fatalf("expected Draft-Until trailer in commit message:\n%s", committedMsg)
		}
		ghOut, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		if string(ghOut) != "draft=true\n" {
			t.Fatalf("GITHUB_OUTPUT = %q, want draft=true", string(ghOut))
		}
		body, err := os.ReadFile(bodyFile)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "Scheduled to mark ready on or after: `2027-01-04T12:00:00Z`") {
			t.Fatalf("unexpected PR body:\n%s", string(body))
		}
	})
}

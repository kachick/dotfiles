package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func testConfig() config {
	return config{
		nixpkgsPath: "/nix/store/fake-nixpkgs",
		repoSrcPath: "/nix/store/fake-dotfiles",
		localPkgs: map[string]struct{}{
			"shuck": {},
			"git-x": {},
			"prs":   {},
		},
		pinnedPkgs: map[string]struct{}{
			"ghadiag":     {},
			"kanata-tray": {},
		},
	}
}

func fakeLookPath(available ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		if slices.Contains(available, name) {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
}

func TestParseArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		args    []string
		wantErr string
		check   func(t *testing.T, got parsedArgs)
	}{
		{
			name:    "missing packages",
			args:    nil,
			wantErr: "Usage:",
		},
		{
			name:    "missing command after dash dash",
			args:    []string{"jq", "--"},
			wantErr: "Missing command after --",
		},
		{
			name:    "unknown flag rejected",
			args:    []string{"--bogus", "jq"},
			wantErr: "unknown flag: --bogus",
		},
		{
			name: "packages and command with dash flag after separator",
			args: []string{"--nix-shell", "jq", "ripgrep", "--", "jq", "-r", ".a"},
			check: func(t *testing.T, got parsedArgs) {
				if !got.useNixShell {
					t.Fatal("expected useNixShell=true")
				}
				if !slices.Equal(got.packages, []string{"jq", "ripgrep"}) {
					t.Fatalf("packages = %v, want [jq ripgrep]", got.packages)
				}
				if !slices.Equal(got.command, []string{"jq", "-r", ".a"}) {
					t.Fatalf("command = %v, want [jq -r .a]", got.command)
				}
			},
		},
		{
			name: "help flag",
			args: []string{"--help"},
			check: func(t *testing.T, got parsedArgs) {
				if !got.showHelp {
					t.Fatal("expected showHelp=true")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseArgs(tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want substring %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			tt.check(t, got)
		})
	}
}

func TestBuildInvocation_NixShellMode(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	baseEnv := []string{"PATH=/bin", "NIX_PATH=/old"}

	t.Run("mixed packages prioritize dotfiles and override nixpkgs input", func(t *testing.T) {
		t.Parallel()
		parsed, err := parseArgs([]string{"jq", "shuck", "ghadiag", "nixpkgs.prs", "--", "shuck", "--version"})
		if err != nil {
			t.Fatalf("parseArgs: %v", err)
		}
		got, err := buildInvocation(cfg, parsed, baseEnv, fakeLookPath("zsh"))
		if err != nil {
			t.Fatalf("buildInvocation: %v", err)
		}
		wantArgs := []string{
			"nix", "shell",
			"--override-input", "nixpkgs", "path:/nix/store/fake-nixpkgs",
			"path:/nix/store/fake-nixpkgs#jq",
			"path:/nix/store/fake-dotfiles#shuck",
			"path:/nix/store/fake-dotfiles#ghadiag",
			"path:/nix/store/fake-nixpkgs#prs",
			"--command", "shuck", "--version",
		}
		if got.binary != "nix" {
			t.Fatalf("binary = %q, want nix", got.binary)
		}
		if !slices.Equal(got.args, wantArgs) {
			t.Fatalf("args =\n  %v\nwant\n  %v", got.args, wantArgs)
		}
	})

	t.Run("nixpkgs only omits override-input and picks bash when zsh missing", func(t *testing.T) {
		t.Parallel()
		parsed, err := parseArgs([]string{"jq"})
		if err != nil {
			t.Fatalf("parseArgs: %v", err)
		}
		got, err := buildInvocation(cfg, parsed, baseEnv, fakeLookPath("bash"))
		if err != nil {
			t.Fatalf("buildInvocation: %v", err)
		}
		wantArgs := []string{
			"nix", "shell",
			"path:/nix/store/fake-nixpkgs#jq",
			"--command", "bash",
		}
		if !slices.Equal(got.args, wantArgs) {
			t.Fatalf("args =\n  %v\nwant\n  %v", got.args, wantArgs)
		}
	})

	t.Run("explicit local and pinned prefixes validate membership", func(t *testing.T) {
		t.Parallel()
		parsed, err := parseArgs([]string{"local.prs", "pinned.ghadiag"})
		if err != nil {
			t.Fatalf("parseArgs: %v", err)
		}
		got, err := buildInvocation(cfg, parsed, baseEnv, fakeLookPath("zsh"))
		if err != nil {
			t.Fatalf("buildInvocation: %v", err)
		}
		wantArgs := []string{
			"nix", "shell",
			"--override-input", "nixpkgs", "path:/nix/store/fake-nixpkgs",
			"path:/nix/store/fake-dotfiles#prs",
			"path:/nix/store/fake-dotfiles#ghadiag",
			"--command", "zsh",
		}
		if !slices.Equal(got.args, wantArgs) {
			t.Fatalf("args =\n  %v\nwant\n  %v", got.args, wantArgs)
		}

		badParsed, _ := parseArgs([]string{"local.nonexistent"})
		if _, err := buildInvocation(cfg, badParsed, baseEnv, fakeLookPath("zsh")); err == nil {
			t.Fatal("expected error for unknown local package")
		}
	})
}

func TestBuildInvocation_LegacyNixShellMode(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	baseEnv := []string{"PATH=/bin", "NIX_PATH=/old"}

	t.Run("runs nix-shell with pinned NIX_PATH and quoted command", func(t *testing.T) {
		t.Parallel()
		parsed, err := parseArgs([]string{"--nix-shell", "openssl", "nixpkgs.pkg-config", "--", "sh", "-c", "echo 'hi there'"})
		if err != nil {
			t.Fatalf("parseArgs: %v", err)
		}
		got, err := buildInvocation(cfg, parsed, baseEnv, fakeLookPath("zsh"))
		if err != nil {
			t.Fatalf("buildInvocation: %v", err)
		}
		if got.binary != "nix-shell" {
			t.Fatalf("binary = %q, want nix-shell", got.binary)
		}
		wantArgs := []string{
			"nix-shell", "--packages", "openssl", "pkg-config",
			"--run", `'sh' '-c' 'echo '\''hi there'\'''`,
		}
		if !slices.Equal(got.args, wantArgs) {
			t.Fatalf("args =\n  %v\nwant\n  %v", got.args, wantArgs)
		}
		if !slices.Contains(got.env, "NIX_PATH=nixpkgs=/nix/store/fake-nixpkgs") {
			t.Fatalf("env missing pinned NIX_PATH: %v", got.env)
		}
		if slices.Contains(got.env, "NIX_PATH=/old") {
			t.Fatalf("env retained old NIX_PATH: %v", got.env)
		}
	})

	t.Run("rejects dotfiles local or pinned package", func(t *testing.T) {
		t.Parallel()
		for _, spec := range []string{"shuck", "ghadiag", "local.shuck", "pinned.ghadiag"} {
			parsed, err := parseArgs([]string{"--nix-shell", spec})
			if err != nil {
				t.Fatalf("parseArgs(%s): %v", spec, err)
			}
			if _, err := buildInvocation(cfg, parsed, baseEnv, fakeLookPath("zsh")); err == nil {
				t.Fatalf("expected error for %s with --nix-shell", spec)
			}
		}
	})
}

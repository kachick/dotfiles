package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func testConfigWithSources() config {
	localSrc := packageSource{
		name:            "local",
		flake:           "path:/nix/store/fake-repo",
		overrideNixpkgs: true,
		pkgs: map[string]struct{}{
			"shuck": {},
			"git-x": {},
			"prs":   {},
		},
	}
	pinnedSrc := packageSource{
		name:            "pinned",
		flake:           "path:/nix/store/fake-repo",
		overrideNixpkgs: true,
		pkgs: map[string]struct{}{
			"ghadiag":     {},
			"kanata-tray": {},
		},
	}
	return config{
		nixpkgsPath: "/nix/store/fake-nixpkgs",
		sources:     []packageSource{localSrc, pinnedSrc},
		sourceByKey: map[string]packageSource{
			"local":  localSrc,
			"pinned": pinnedSrc,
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

func fakeEnv(vars map[string]string) func(string) string {
	return func(key string) string {
		return vars[key]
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

func TestLoadConfig(t *testing.T) {
	t.Parallel()

	t.Run("missing default sources file is allowed", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		cfg, err := loadConfig(
			fakeEnv(map[string]string{
				nixpkgsPathEnv:    "/nix/store/fake-nixpkgs",
				"XDG_CONFIG_HOME": tmp,
			}),
			func() (string, error) { return tmp, nil },
		)
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if cfg.nixpkgsPath != "/nix/store/fake-nixpkgs" {
			t.Fatalf("nixpkgsPath = %q, want /nix/store/fake-nixpkgs", cfg.nixpkgsPath)
		}
		if len(cfg.sources) != 0 {
			t.Fatalf("sources = %v, want empty", cfg.sources)
		}
	})

	t.Run("loads XDG sources.json", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "p")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		content := `{"sources":[{"name":"local","flake":"path:/nix/store/repo","overrideNixpkgs":true,"packages":["shuck"]}]}`
		if err := os.WriteFile(filepath.Join(cfgDir, "sources.json"), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		cfg, err := loadConfig(
			fakeEnv(map[string]string{
				nixpkgsPathEnv:    "/nix/store/fake-nixpkgs",
				"XDG_CONFIG_HOME": tmp,
			}),
			func() (string, error) { return "/unused", nil },
		)
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if len(cfg.sources) != 1 || cfg.sources[0].name != "local" {
			t.Fatalf("sources = %+v, want 1 local source", cfg.sources)
		}
	})

	t.Run("explicit P_CONFIG fails closed when missing", func(t *testing.T) {
		t.Parallel()
		_, err := loadConfig(
			fakeEnv(map[string]string{
				nixpkgsPathEnv: "/nix/store/fake-nixpkgs",
				configPathEnv:  filepath.Join(t.TempDir(), "missing.json"),
			}),
			func() (string, error) { return "/unused", nil },
		)
		if err == nil {
			t.Fatal("expected error for missing explicit P_CONFIG")
		}
	})

	t.Run("rejects unknown JSON fields and reserved names", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			body string
		}{
			{
				name: "unknown field",
				body: `{"sources":[],"extra":true}`,
			},
			{
				name: "reserved nixpkgs name",
				body: `{"sources":[{"name":"nixpkgs","flake":"path:/nix/store/repo","packages":["jq"]}]}`,
			},
			{
				name: "duplicate source name",
				body: `{"sources":[{"name":"local","flake":"path:/a","packages":["x"]},{"name":"local","flake":"path:/b","packages":["y"]}]}`,
			},
			{
				name: "flake containing fragment",
				body: `{"sources":[{"name":"local","flake":"path:/a#x","packages":["x"]}]}`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if _, _, err := parseSourcesJSON([]byte(tc.body), "sources.json"); err == nil {
					t.Fatalf("expected error for %s", tc.name)
				}
			})
		}
	})
}

func TestBuildInvocation_NixShellMode(t *testing.T) {
	t.Parallel()

	cfg := testConfigWithSources()
	baseEnv := []string{"PATH=/bin", "NIX_PATH=/old"}

	t.Run("mixed packages prioritize configured sources and override nixpkgs input", func(t *testing.T) {
		t.Parallel()
		parsed, err := parseArgs([]string{"jq", "shuck", "ghadiag", "nixpkgs.prs", "python3Packages.requests", "--", "shuck", "--version"})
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
			"path:/nix/store/fake-repo#shuck",
			"path:/nix/store/fake-repo#ghadiag",
			"path:/nix/store/fake-nixpkgs#prs",
			"path:/nix/store/fake-nixpkgs#python3Packages.requests",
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
		cleanCfg := config{
			nixpkgsPath: "/nix/store/fake-nixpkgs",
			sourceByKey: make(map[string]packageSource),
		}
		parsed, err := parseArgs([]string{"jq"})
		if err != nil {
			t.Fatalf("parseArgs: %v", err)
		}
		got, err := buildInvocation(cleanCfg, parsed, baseEnv, fakeLookPath("bash"))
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

	t.Run("explicit configured source prefixes validate membership", func(t *testing.T) {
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
			"path:/nix/store/fake-repo#prs",
			"path:/nix/store/fake-repo#ghadiag",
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

	cfg := testConfigWithSources()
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

	t.Run("rejects packages from configured sources", func(t *testing.T) {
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

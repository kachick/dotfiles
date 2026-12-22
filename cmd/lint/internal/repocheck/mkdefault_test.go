package repocheck

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMkDefaultScopeForFile(t *testing.T) {
	cases := []struct {
		path      string
		wantScope string
		wantOK    bool
	}{
		{"nixos/configuration.nix", "nixos", true},
		{"nixos/modules/desktop-base.nix", "nixos", true},
		{"nixos/hosts/desktop-free/hardware-configuration.nix", "", false},
		{"home-manager/kachick.nix", "hm", true},
		{"pkgs/by-name/gi/git-x/package.nix", "", false},
		{"flake.nix", "", false},
	}

	for _, tc := range cases {
		scope, ok := mkDefaultScopeForFile(tc.path)
		if scope != tc.wantScope || ok != tc.wantOK {
			t.Errorf("mkDefaultScopeForFile(%q) = (%q, %v), want (%q, %v)", tc.path, scope, ok, tc.wantScope, tc.wantOK)
		}
	}
}

func TestExtractMkDefaultSites(t *testing.T) {
	src := `{ lib, pkgs, config, ... }:
{
  imports = [ ./other.nix ];
  options.foo.enable = lib.mkEnableOption "foo";
  config = {
    boot.loader.systemd-boot.enable = lib.mkDefault true;
    console.keyMap = pkgs.lib.mkDefault "us";
    services = lib.mkIf config.foo.enable {
      resolved.enable = lib.mkDefault true;
    };
    programs = lib.mkMerge [
      { git.settings.user.signingkey = lib.mkDefault "key"; }
    ];
  };
}
`
	tmp := filepath.Join(t.TempDir(), "mod.nix")
	if err := os.WriteFile(tmp, []byte(src), 0o644); err != nil {
		t.Fatalf("write temp nix: %v", err)
	}

	ast, err := parseNixFile(tmp)
	if err != nil {
		t.Fatalf("parseNixFile: %v", err)
	}

	sites := extractMkDefaultSites(ast, []byte(src), "nixos/mod.nix", "nixos")
	wantPaths := []string{
		"boot.loader.systemd-boot.enable",
		"console.keyMap",
		"services.resolved.enable",
		"programs.git.settings.user.signingkey",
	}
	var gotPaths []string
	for _, s := range sites {
		gotPaths = append(gotPaths, strings.Join(s.Path, "."))
	}
	if !slices.Equal(gotPaths, wantPaths) {
		t.Fatalf("got paths %v, want %v", gotPaths, wantPaths)
	}
}

func TestAttachAllowComments(t *testing.T) {
	t.Run("accepts inline and contiguous block allow comments with reason", func(t *testing.T) {
		src := `{ lib, ... }:
{
  # Extra explanation
  # repocheck: allow-unused-mkdefault: overridden in external host repo
  # Trailing note
  foo.bar = lib.mkDefault true;
  baz = lib.mkDefault 1; # repocheck: allow-unused-mkdefault: external consumer
}
`
		sites := []mkDefaultSite{
			{File: "nixos/a.nix", Scope: "nixos", Path: []string{"foo", "bar"}, Line: 6},
			{File: "nixos/a.nix", Scope: "nixos", Path: []string{"baz"}, Line: 7},
		}
		if errs := attachAllowComments([]byte(src), "nixos/a.nix", sites); len(errs) != 0 {
			t.Fatalf("unexpected errors: %v", errs)
		}
		if !sites[0].Allowed || sites[0].AllowLine != 4 {
			t.Errorf("site[0] = %+v, want Allowed at line 4", sites[0])
		}
		if !sites[1].Allowed || sites[1].AllowLine != 7 {
			t.Errorf("site[1] = %+v, want Allowed at line 7", sites[1])
		}
	})

	t.Run("rejects missing reason and orphaned comments", func(t *testing.T) {
		src := `{ lib, ... }:
{
  # repocheck: allow-unused-mkdefault
  a = lib.mkDefault true;

  # repocheck: allow-unused-mkdefault: separated by blank line

  b = lib.mkDefault false;
}
`
		sites := []mkDefaultSite{
			{File: "nixos/a.nix", Scope: "nixos", Path: []string{"a"}, Line: 4},
			{File: "nixos/a.nix", Scope: "nixos", Path: []string{"b"}, Line: 8},
		}
		errs := attachAllowComments([]byte(src), "nixos/a.nix", sites)
		if len(errs) != 2 {
			t.Fatalf("got %d errors (%v), want 2", len(errs), errs)
		}
		if !strings.Contains(errs[0].Error(), "requires a reason") {
			t.Errorf("errs[0] = %v, want missing reason error", errs[0])
		}
		if !strings.Contains(errs[1].Error(), "orphaned") {
			t.Errorf("errs[1] = %v, want orphaned error", errs[1])
		}
	})
}

func TestValidateMkDefaultOverrides(t *testing.T) {
	unused := mkDefaultSite{File: "nixos/a.nix", Scope: "nixos", Path: []string{"a"}, Line: 2}
	unusedAllowed := mkDefaultSite{File: "nixos/a.nix", Scope: "nixos", Path: []string{"b"}, Line: 3, Allowed: true, AllowLine: 3}
	used := mkDefaultSite{File: "nixos/a.nix", Scope: "nixos", Path: []string{"c"}, Line: 4}
	usedStaleAllow := mkDefaultSite{File: "nixos/a.nix", Scope: "nixos", Path: []string{"d"}, Line: 5, Allowed: true, AllowLine: 4}

	overridden := map[string]bool{
		unused.key():         false,
		unusedAllowed.key():  false,
		used.key():           true,
		usedStaleAllow.key(): true,
	}

	errs := validateMkDefaultOverrides([]mkDefaultSite{unused, unusedAllowed, used, usedStaleAllow}, overridden)
	if len(errs) != 2 {
		t.Fatalf("got %d errors (%v), want 2", len(errs), errs)
	}
	if !strings.Contains(errs[0].Error(), "unused lib.mkDefault") {
		t.Errorf("errs[0] = %v, want unused error", errs[0])
	}
	if !strings.Contains(errs[1].Error(), "stale") {
		t.Errorf("errs[1] = %v, want stale allow error", errs[1])
	}
}

func TestMkDefaultEvalHelpers(t *testing.T) {
	expr := "let\n" + mkDefaultEvalHelpers + `
  nixosConfigs = [
    {
      # Overridden: nixpkgs drops the lower-priority mkDefault entry from definitionsWithLocations.
      graph = [
        {
          disabled = false;
          file = "/nix/store/src/nixos/base.nix";
          imports = [
            { disabled = false; file = "/nix/store/src/nixos/override.nix"; imports = []; }
          ];
        }
      ];
      options = {
        foo.enable = {
          _type = "option";
          highestPrio = 100;
          definitionsWithLocations = [
            { file = "/nix/store/src/nixos/override.nix"; value = true; }
          ];
        };
        nested.settings = {
          _type = "option";
          highestPrio = 100;
          definitionsWithLocations = [
            { file = "/nix/store/src/nixos/base.nix"; value = { Key = { _type = "override"; priority = 1000; content = false; }; }; }
            { file = "/nix/store/src/nixos/override.nix"; value = { Key = true; }; }
          ];
        };
      };
    }
    {
      # Not overridden: only base.nix defines the option at priority 1000.
      graph = [
        { disabled = false; file = "/nix/store/src/nixos/base.nix"; imports = []; }
        { disabled = true; file = "/nix/store/src/nixos/disabled.nix"; imports = []; }
      ];
      options = {
        foo.enable = {
          _type = "option";
          highestPrio = 1000;
          definitionsWithLocations = [
            { file = "/nix/store/src/nixos/base.nix"; value = { _type = "override"; priority = 1000; content = false; }; }
          ];
        };
        bar.enable = {
          _type = "option";
          highestPrio = 1000;
          definitionsWithLocations = [
            { file = "/nix/store/src/nixos/base.nix"; value = { _type = "override"; priority = 1000; content = false; }; }
          ];
        };
      };
    }
    {
      # Unrelated config sets bar.enable at prio 100 without importing base.nix.
      graph = [
        { disabled = false; file = "/nix/store/src/nixos/other.nix"; imports = []; }
        { disabled = true; file = "/nix/store/src/nixos/disabled.nix"; imports = []; }
      ];
      options = {
        bar.enable = {
          _type = "option";
          highestPrio = 100;
          definitionsWithLocations = [
            { file = "/nix/store/src/nixos/other.nix"; value = true; }
          ];
        };
        baz.enable = {
          _type = "option";
          highestPrio = 100;
          definitionsWithLocations = [
            { file = "/nix/store/src/nixos/other.nix"; value = true; }
          ];
        };
      };
    }
  ];
  sites = [
    { key = "overridden"; file = "nixos/base.nix"; scope = "nixos"; path = [ "foo" "enable" ]; }
    { key = "nested"; file = "nixos/base.nix"; scope = "nixos"; path = [ "nested" "settings" "Key" ]; }
    { key = "unrelated-override"; file = "nixos/base.nix"; scope = "nixos"; path = [ "bar" "enable" ]; }
    { key = "disabled-import"; file = "nixos/disabled.nix"; scope = "nixos"; path = [ "baz" "enable" ]; }
  ];
in evalSites nixosConfigs [] sites
`

	cmd := exec.Command("iets", "eval", "--json", "--lint", "all=off", "--expr", expr)
	cmd.Env = append(os.Environ(), "IETS_PROGRESS=false")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("iets eval failed: %v\n%s", err, stderr.String())
	}

	var got map[string]bool
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &got); err != nil {
		t.Fatalf("decode output: %v", err)
	}

	want := map[string]bool{
		"overridden":         true,
		"nested":             true,
		"unrelated-override": false,
		"disabled-import":    false,
	}
	for k, wantVal := range want {
		if got[k] != wantVal {
			t.Errorf("site %q = %v, want %v", k, got[k], wantVal)
		}
	}
}

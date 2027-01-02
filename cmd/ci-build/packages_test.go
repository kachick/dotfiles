package main

import (
	"encoding/json/v2"
	"os/exec"
	"strings"
	"testing"
)

// TestUpdateScripts_FlakeArg verifies that all packages marked with `update: true`
// in pkgs/list.json that use nix-update-script include `--flake` in extraArgs.
// nix-update does not automatically propagate `--flake` to child update scripts:
// https://github.com/Mic92/nix-update/pull/330
func TestUpdateScripts_FlakeArg(t *testing.T) {
	if _, err := exec.LookPath("nix"); err != nil {
		t.Skip("skipping test: nix is not installed in PATH")
	}

	repoRootBytes, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatalf("failed to detect repository root: %v", err)
	}
	repoRoot := strings.TrimSpace(string(repoRootBytes))

	expr := `
let
  flake = builtins.getFlake (toString ./.);
  system = builtins.currentSystem;
  pkgs = flake.packages.${system};
  config = builtins.fromJSON (builtins.readFile ./pkgs/list.json);
  lib = flake.inputs.nixpkgs.lib;

  updatePkgs = lib.filterAttrs (_: cfg: cfg.update or false) config.packages;

  checkPkg = name: _:
    let
      pkg = pkgs.${name} or null;
      script = if pkg != null then (pkg.passthru.updateScript or pkg.updateScript or null) else null;
    in
    if builtins.isList script && builtins.any (arg: lib.hasSuffix "/bin/nix-update" (toString arg)) script then
      if builtins.elem "--flake" script then
        null
      else
        "${name}: updateScript uses nix-update-script but is missing \"--flake\" in extraArgs"
    else
      null;

  errors = lib.filter (e: e != null) (lib.mapAttrsToList checkPkg updatePkgs);
in
errors
`
	cmd := exec.Command("nix", "eval", "--impure", "--json", "--expr", expr)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			t.Fatalf("evaluating updateScripts via nix: %s: %v", string(exitErr.Stderr), err)
		}
		t.Fatalf("evaluating updateScripts via nix: %v", err)
	}

	var errList []string
	if err := json.Unmarshal(out, &errList); err != nil {
		t.Fatalf("unmarshaling updateScripts eval result: %v", err)
	}

	if len(errList) > 0 {
		t.Errorf("updateScript validation failed:\n  %s", strings.Join(errList, "\n  "))
	}
}

// TestUpdatePackages_MinAgeSource verifies that every OSS package with `update: true`
// either exposes GitHub src metadata for minimum release age checks or opts out
// explicitly with `"minAge": "none"` and a `note` in pkgs/list.json.
func TestUpdatePackages_MinAgeSource(t *testing.T) {
	if _, err := exec.LookPath("nix"); err != nil {
		t.Skip("skipping test: nix is not installed in PATH")
	}

	repoRootBytes, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatalf("failed to detect repository root: %v", err)
	}
	repoRoot := strings.TrimSpace(string(repoRootBytes))

	pf, err := loadPackagesConfig(repoRoot + "/pkgs/list.json")
	if err != nil {
		t.Fatalf("loading pkgs/list.json: %v", err)
	}

	expr := `
let
  flake = builtins.getFlake (toString ./.);
  system = builtins.currentSystem;
  pkgs = flake.packages.${system};
  config = builtins.fromJSON (builtins.readFile ./pkgs/list.json);
  lib = flake.inputs.nixpkgs.lib;

  ossUpdatePkgs = lib.filterAttrs (_: cfg: (cfg.update or false) && !(cfg.unfree or false)) config.packages;

  checkPkg = name: cfg:
    let
      pkg = pkgs.${name} or null;
      src = if pkg != null then (pkg.src or null) else null;
      hasOwner = src != null && (src.owner or null) != null && src.owner != "";
      hasRepo = src != null && (src.repo or null) != null && src.repo != "";
      hasRef = src != null && (((src.tag or null) != null && src.tag != "") || ((src.rev or null) != null && src.rev != ""));
      minAge = cfg.minAge or "";
    in
    if minAge == "none" then
      null
    else if hasOwner && hasRepo && hasRef then
      null
    else
      "${name}: OSS update package lacks GitHub src metadata (owner/repo/tag|rev); set \"minAge\": \"none\" with a \"note\" in pkgs/list.json if release age cannot be checked";

  errors = lib.filter (e: e != null) (lib.mapAttrsToList checkPkg ossUpdatePkgs);
in
errors
`
	cmd := exec.Command("nix", "eval", "--impure", "--json", "--expr", expr)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			t.Fatalf("evaluating min-age sources via nix: %s: %v", string(exitErr.Stderr), err)
		}
		t.Fatalf("evaluating min-age sources via nix: %v", err)
	}

	var errList []string
	if err := json.Unmarshal(out, &errList); err != nil {
		t.Fatalf("unmarshaling min-age source eval result: %v", err)
	}

	if len(errList) > 0 {
		t.Errorf("min-age source validation failed:\n  %s", strings.Join(errList, "\n  "))
	}

	// Ensure at least one package was checked so the test cannot silently pass on an empty config.
	if len(pf.Packages) == 0 {
		t.Fatal("pkgs/list.json has no packages")
	}
}

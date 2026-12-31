package main

import (
	"os/exec"
	"slices"
	"testing"
)

func TestListFreeBuildablePackages(t *testing.T) {
	pf := &PackagesFile{
		Packages: map[string]PackageConfig{
			"zed-editor":      {Build: true, Test: false},
			"antigravity-cli": {Build: true, Test: true, Unfree: true},
			"lima":            {Build: false, Test: false, Update: true},
			"conoha-cli":      {Build: true, Test: true},
		},
	}

	got := listFreeBuildablePackages(pf)
	want := []string{"conoha-cli", "zed-editor"}
	if !slices.Equal(got, want) {
		t.Errorf("listFreeBuildablePackages() = %v, want %v", got, want)
	}
}

func TestQuoteNixString(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "git-x", want: `"git-x"`},
		{in: `a"b\c`, want: `"a\"b\\c"`},
		{in: "${foo}", want: `"\${foo}"`},
		{in: "$bar", want: `"$bar"`},
	}

	for _, tt := range tests {
		if got := quoteNixString(tt.in); got != tt.want {
			t.Errorf("quoteNixString(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestParsePackagesMetaJSONAndCollectPromoteTargets(t *testing.T) {
	raw := []byte(`{
		"git-x": {"license": {"free": true}, "outputs": ["out"]},
		"ibus": {"license": {"free": true}, "outputs": ["out", "dev", "installedTests"]},
		"secret-unfree": {"license": {"free": false}, "outputs": ["out"]}
	}`)

	meta, err := parsePackagesMetaJSON(raw)
	if err != nil {
		t.Fatalf("parsePackagesMetaJSON failed: %v", err)
	}

	got, err := collectPromotePackageTargets([]string{"git-x", "ibus", "secret-unfree"}, meta)
	if err != nil {
		t.Fatalf("collectPromotePackageTargets failed: %v", err)
	}

	want := []string{".#git-x", ".#ibus^out,dev"}
	if !slices.Equal(got, want) {
		t.Errorf("collectPromotePackageTargets() = %v, want %v", got, want)
	}
}

func TestCollectPromotePackageTargets_MissingMetaFailsClosed(t *testing.T) {
	_, err := collectPromotePackageTargets([]string{"missing"}, map[string]packageMeta{})
	if err == nil {
		t.Fatal("expected error for missing package metadata, got nil")
	}
}

func TestBuildPromoteTargetGroups(t *testing.T) {
	groups := buildPromoteTargetGroups([]string{".#git-x", ".#ibus^out,dev"}, true, true)
	if len(groups) != 3 {
		t.Fatalf("len(groups) = %d, want 3", len(groups))
	}
	if groups[0].name != "packages" || !slices.Equal(groups[0].targets, []string{".#git-x", ".#ibus^out,dev"}) {
		t.Errorf("groups[0] = %+v, unexpected", groups[0])
	}
	if groups[1].name != "home-manager" || !slices.Equal(groups[1].targets, []string{promoteHomeManagerTarget}) {
		t.Errorf("groups[1] = %+v, unexpected", groups[1])
	}
	if groups[2].name != "nixos" || !slices.Equal(groups[2].targets, promoteNixosTargets) {
		t.Errorf("groups[2] = %+v, unexpected", groups[2])
	}
}

func TestRunPromote_NoTargetsSkipsWithoutOutPathsDir(t *testing.T) {
	t.Setenv("CI_BUILD_OUT_PATHS_DIR", "")
	if err := runPromote(nil); err != nil {
		t.Fatalf("expected nil when no targets enabled, got: %v", err)
	}
}

func TestRunPromote_RequiresOutPathsDirWhenEnabled(t *testing.T) {
	t.Setenv("CI_BUILD_OUT_PATHS_DIR", "")
	if err := runPromote([]string{"--home-manager"}); err == nil {
		t.Fatal("expected error when CI_BUILD_OUT_PATHS_DIR is empty, got nil")
	}
}

func TestEvalPackagesMeta(t *testing.T) {
	if _, err := exec.LookPath("nix"); err != nil {
		t.Skip("skipping test: nix is not installed in PATH")
	}

	repoRoot, err := gitRepoRoot()
	if err != nil {
		t.Fatalf("gitRepoRoot failed: %v", err)
	}
	sys, err := getCurrentNixSystem()
	if err != nil {
		t.Fatalf("getCurrentNixSystem failed: %v", err)
	}

	meta, err := evalPackagesMeta(repoRoot, sys, []string{"git-x", "ibus", "antigravity-cli"})
	if err != nil {
		t.Fatalf("evalPackagesMeta failed: %v", err)
	}

	if !meta["git-x"].isFree {
		t.Errorf("expected git-x to be free")
	}
	if got := packageBuildTarget("ibus", meta["ibus"].outputs); got != ".#ibus^out,dev" {
		t.Errorf("packageBuildTarget(ibus) = %q, want %q", got, ".#ibus^out,dev")
	}
	if meta["antigravity-cli"].isFree {
		t.Errorf("expected antigravity-cli to be unfree")
	}
}

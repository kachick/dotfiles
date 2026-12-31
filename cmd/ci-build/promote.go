package main

import (
	"bytes"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const (
	promoteHomeManagerTarget = `.#homeConfigurations."github-actions@ubuntu-26.04".activationPackage`
)

var promoteNixosTargets = []string{
	".#nixosConfigurations.desktop-free.config.system.build.toplevel",
	".#nixosConfigurations.wsl.config.system.build.toplevel",
}

type promoteTargetGroup struct {
	name    string
	targets []string
}

func runPromote(args []string) error {
	fs := flag.NewFlagSet("promote", flag.ContinueOnError)
	includePackages := fs.Bool("packages", false, "Substitute and record free packages from pkgs/list.json")
	includeHomeManager := fs.Bool("home-manager", false, "Substitute and record CI home-manager activationPackage")
	includeNixos := fs.Bool("nixos", false, "Substitute and record CI NixOS configurations")
	archFlag := fs.String("arch", "", "Target system architecture (defaults to nix builtins.currentSystem)")
	outPathsDirFlag := fs.String("out-paths-dir", "", "Directory to record output paths (defaults to CI_BUILD_OUT_PATHS_DIR)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if !*includePackages && !*includeHomeManager && !*includeNixos {
		fmt.Println("No promote targets enabled; skipping.")
		return nil
	}

	outPathsDir := strings.TrimSpace(*outPathsDirFlag)
	if outPathsDir == "" {
		outPathsDir = strings.TrimSpace(os.Getenv("CI_BUILD_OUT_PATHS_DIR"))
	}
	if outPathsDir == "" {
		return fmt.Errorf("--out-paths-dir or CI_BUILD_OUT_PATHS_DIR is required")
	}

	var packageTargets []string
	if *includePackages {
		repoRoot, err := gitRepoRoot()
		if err != nil {
			return err
		}

		arch := *archFlag
		if arch == "" {
			detectedArch, err := getCurrentNixSystem()
			if err != nil {
				return err
			}
			arch = detectedArch
		}

		pf, err := loadPackagesConfig(filepath.Join(repoRoot, "pkgs", "list.json"))
		if err != nil {
			return fmt.Errorf("loading pkgs/list.json: %w", err)
		}

		freeNames := listFreeBuildablePackages(pf)
		if len(freeNames) > 0 {
			meta, err := evalPackagesMeta(repoRoot, arch, freeNames)
			if err != nil {
				return err
			}
			packageTargets, err = collectPromotePackageTargets(freeNames, meta)
			if err != nil {
				return err
			}
		}
	}

	groups := buildPromoteTargetGroups(packageTargets, *includeHomeManager, *includeNixos)
	for _, group := range groups {
		fmt.Printf("Substituting %s (%d target(s))...\n", group.name, len(group.targets))
		outPaths, err := buildFlakeTargetsOutPaths(group.targets)
		if err != nil {
			return fmt.Errorf("substituting %s: %w", group.name, err)
		}
		if err := recordOutPaths(outPathsDir, group.name, outPaths); err != nil {
			return err
		}
	}

	return nil
}

func listFreeBuildablePackages(pf *PackagesFile) []string {
	var names []string
	for name, cfg := range pf.Packages {
		if cfg.Build && !cfg.Unfree {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func quoteNixString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := range len(s) {
		switch s[i] {
		case '\\', '"':
			b.WriteByte('\\')
		case '$':
			if i+1 < len(s) && s[i+1] == '{' {
				b.WriteByte('\\')
			}
		}
		b.WriteByte(s[i])
	}
	b.WriteByte('"')
	return b.String()
}

func buildBatchMetaEvalExpr(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = quoteNixString(name)
	}
	return fmt.Sprintf(
		`pkgs: builtins.listToAttrs (map (name: let p = pkgs.${name}; in { inherit name; value = { license = p.meta.license or null; outputs = p.outputs or [ "out" ]; }; }) [ %s ])`,
		strings.Join(quoted, " "),
	)
}

func parsePackagesMetaJSON(data []byte) (map[string]packageMeta, error) {
	var raw map[string]struct {
		License any      `json:"license"`
		Outputs []string `json:"outputs"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parsing package metadata map: %w", err)
	}

	result := make(map[string]packageMeta, len(raw))
	for name, entry := range raw {
		free, err := isLicenseValueFree(entry.License)
		if err != nil {
			return nil, fmt.Errorf("parsing license for %s: %w", name, err)
		}
		result[name] = packageMeta{
			isFree:  free,
			outputs: entry.Outputs,
		}
	}
	return result, nil
}

func evalPackagesMeta(repoRoot, arch string, names []string) (map[string]packageMeta, error) {
	if len(names) == 0 {
		return map[string]packageMeta{}, nil
	}
	target := fmt.Sprintf("%s#packages.%s", repoRoot, arch)
	applyExpr := buildBatchMetaEvalExpr(names)
	cmd := exec.Command("nix", "eval", "--no-update-lock-file", "--json", target, "--apply", applyExpr)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate batch package metadata: %w", err)
	}
	return parsePackagesMetaJSON(out)
}

func collectPromotePackageTargets(names []string, meta map[string]packageMeta) ([]string, error) {
	targets := make([]string, 0, len(names))
	for _, name := range names {
		m, ok := meta[name]
		if !ok {
			return nil, fmt.Errorf("missing evaluated metadata for package %s", name)
		}
		if !m.isFree {
			fmt.Printf("Skipping unfree package during promote: %s\n", name)
			continue
		}
		targets = append(targets, packageBuildTarget(name, m.outputs))
	}
	return targets, nil
}

func buildPromoteTargetGroups(packageTargets []string, includeHomeManager, includeNixos bool) []promoteTargetGroup {
	var groups []promoteTargetGroup
	if len(packageTargets) > 0 {
		groups = append(groups, promoteTargetGroup{
			name:    "packages",
			targets: packageTargets,
		})
	}
	if includeHomeManager {
		groups = append(groups, promoteTargetGroup{
			name:    "home-manager",
			targets: []string{promoteHomeManagerTarget},
		})
	}
	if includeNixos {
		groups = append(groups, promoteTargetGroup{
			name:    "nixos",
			targets: append([]string(nil), promoteNixosTargets...),
		})
	}
	return groups
}

func buildFlakeTargetsOutPaths(targets []string) ([]string, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	args := []string{"build", "--no-update-lock-file", "--no-link", "--print-out-paths", "--no-keep-build-log", "--show-trace", "--"}
	args = append(args, targets...)

	var outBuf bytes.Buffer
	cmd := exec.Command("nix", args...)
	cmd.Stdout = io.MultiWriter(os.Stdout, &outBuf)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return strings.Fields(outBuf.String()), nil
}

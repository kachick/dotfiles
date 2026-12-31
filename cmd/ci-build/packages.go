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
	"strconv"
	"strings"
	"time"
)

type packagesOptions struct {
	arch        string
	maxJobs     int
	cores       int
	outPathsDir string
}

func parsePackagesArgs(args []string) (packagesOptions, error) {
	fs := flag.NewFlagSet("packages", flag.ContinueOnError)
	archFlag := fs.String("arch", "", "Target system architecture (defaults to nix builtins.currentSystem)")
	maxJobsFlag := fs.Int("max-jobs", 1, "Maximum number of concurrent Nix builds (--max-jobs)")
	coresFlag := fs.Int("cores", 0, "Number of CPU cores per Nix build (--cores, 0 uses all)")
	outPathsDirFlag := fs.String("out-paths-dir", "", "Directory to record output paths (defaults to CI_BUILD_OUT_PATHS_DIR)")
	if err := fs.Parse(args); err != nil {
		return packagesOptions{}, err
	}
	if fs.NArg() > 0 {
		return packagesOptions{}, fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *maxJobsFlag < 1 {
		return packagesOptions{}, fmt.Errorf("--max-jobs must be >= 1, got %d", *maxJobsFlag)
	}
	if *coresFlag < 0 {
		return packagesOptions{}, fmt.Errorf("--cores must be >= 0, got %d", *coresFlag)
	}

	outPathsDir := strings.TrimSpace(*outPathsDirFlag)
	if outPathsDir == "" {
		outPathsDir = strings.TrimSpace(os.Getenv("CI_BUILD_OUT_PATHS_DIR"))
	}

	return packagesOptions{
		arch:        *archFlag,
		maxJobs:     *maxJobsFlag,
		cores:       *coresFlag,
		outPathsDir: outPathsDir,
	}, nil
}

func runPackages(args []string) error {
	opts, err := parsePackagesArgs(args)
	if err != nil {
		return err
	}

	repoRoot, err := gitRepoRoot()
	if err != nil {
		return err
	}

	arch := opts.arch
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
	if len(freeNames) == 0 {
		fmt.Println("No free buildable packages found.")
		return nil
	}

	meta, err := evalPackagesMeta(repoRoot, arch, freeNames)
	if err != nil {
		return err
	}

	buildTargets, err := collectPromotePackageTargets(freeNames, meta)
	if err != nil {
		return err
	}

	if len(buildTargets) == 0 {
		fmt.Println("No free package targets to build.")
		return nil
	}

	// Build all free packages in a single `nix build` invocation so Nix enforces
	// --max-jobs across the whole runner instead of running parallel clients that
	// oversubscribe CPU and memory when flake.lock invalidates every cache entry.
	buildStart := time.Now()
	fmt.Printf("Building %d free package(s) with --max-jobs %d --cores %d...\n", len(buildTargets), opts.maxJobs, opts.cores)
	outPaths, err := buildBatchTargets(buildTargets, opts.maxJobs, opts.cores, true)
	buildElapsed := time.Since(buildStart)
	if err != nil {
		return fmt.Errorf("building packages: %w", err)
	}

	if opts.outPathsDir != "" {
		if err := recordOutPaths(opts.outPathsDir, "packages", outPaths); err != nil {
			return err
		}
	}

	testNames := listFreeTestablePackages(pf, meta)
	var testTargets []string
	var testElapsed time.Duration
	if len(testNames) > 0 {
		testPathsByPkg, err := evalPackagesTestPaths(repoRoot, arch, testNames)
		if err != nil {
			return err
		}
		for _, name := range testNames {
			paths := testPathsByPkg[name]
			if len(paths) == 0 {
				continue
			}
			testTargets = append(testTargets, packageTestBuildTargets(name, arch, paths)...)
		}

		if len(testTargets) == 0 {
			fmt.Println("No passthru.tests found for free packages, skipping.")
		} else {
			testStart := time.Now()
			fmt.Printf("Running %d passthru.tests derivation(s) with --max-jobs %d --cores %d...\n", len(testTargets), opts.maxJobs, opts.cores)
			if _, err := buildBatchTargets(testTargets, opts.maxJobs, opts.cores, false); err != nil {
				return fmt.Errorf("running package tests: %w", err)
			}
			testElapsed = time.Since(testStart)
		}
	}

	if summaryPath := strings.TrimSpace(os.Getenv("GITHUB_STEP_SUMMARY")); summaryPath != "" {
		summary := formatPackagesSummary(opts, len(buildTargets), len(testTargets), buildElapsed, testElapsed)
		if err := appendStepSummary(summaryPath, summary); err != nil {
			return fmt.Errorf("writing step summary: %w", err)
		}
	}

	return nil
}

func listFreeTestablePackages(pf *PackagesFile, meta map[string]packageMeta) []string {
	var names []string
	for _, name := range listFreeBuildablePackages(pf) {
		cfg := pf.Packages[name]
		if !cfg.Test {
			continue
		}
		m, ok := meta[name]
		if !ok || !m.isFree {
			continue
		}
		names = append(names, name)
	}
	return names
}

func buildBatchTargets(targets []string, maxJobs, cores int, printOutPaths bool) ([]string, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	args := buildBatchNixArgs(targets, maxJobs, cores, printOutPaths)
	var outBuf bytes.Buffer
	cmd := exec.Command("nix", args...)
	if printOutPaths {
		cmd.Stdout = io.MultiWriter(os.Stdout, &outBuf)
	} else {
		cmd.Stdout = os.Stdout
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if !printOutPaths {
		return nil, nil
	}
	return strings.Fields(outBuf.String()), nil
}

func buildBatchNixArgs(targets []string, maxJobs, cores int, printOutPaths bool) []string {
	args := []string{
		"build",
		"--no-update-lock-file",
		"--max-jobs", strconv.Itoa(maxJobs),
		"--cores", strconv.Itoa(cores),
		"--no-link",
		"--no-keep-build-log",
		"--show-trace",
	}
	if printOutPaths {
		args = append(args, "--print-out-paths")
	}
	args = append(args, "--")
	args = append(args, targets...)
	return args
}

func buildBatchTestPathsEvalExpr(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = quoteNixString(name)
	}
	return fmt.Sprintf(
		`pkgs:
let
  isDrv = v: builtins.isAttrs v && (v.type or null) == "derivation";
  collect =
    prefix: recurse: v:
    if isDrv v then
      [ prefix ]
    else if builtins.isAttrs v && (recurse || (v.recurseForDerivations or false)) then
      builtins.concatLists (
        map (name: collect (prefix ++ [ name ]) false v.${name}) (builtins.attrNames v)
      )
    else
      [ ];
in
builtins.listToAttrs (map (name: { inherit name; value = collect [ ] true (pkgs.${name}.passthru.tests or null); }) [ %s ])`,
		strings.Join(quoted, " "),
	)
}

func evalPackagesTestPaths(repoRoot, arch string, names []string) (map[string][][]string, error) {
	if len(names) == 0 {
		return map[string][][]string{}, nil
	}
	target := fmt.Sprintf("%s#packages.%s", repoRoot, arch)
	applyExpr := buildBatchTestPathsEvalExpr(names)
	cmd := exec.Command("nix", "eval", "--no-update-lock-file", "--json", target, "--apply", applyExpr)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate batch package tests: %w", err)
	}
	var result map[string][][]string
	if err := json.Unmarshal(out, &result); err != nil {
		return nil, fmt.Errorf("parsing batch package test paths: %w", err)
	}
	return result, nil
}

func formatPackagesSummary(opts packagesOptions, packageCount, testCount int, buildElapsed, testElapsed time.Duration) string {
	var sb strings.Builder
	sb.WriteString("### Packages Build Summary\n\n")
	sb.WriteString("| Setting | Value |\n")
	sb.WriteString("| --- | --- |\n")
	fmt.Fprintf(&sb, "| `--max-jobs` | `%d` |\n", opts.maxJobs)
	fmt.Fprintf(&sb, "| `--cores` | `%d` |\n", opts.cores)
	fmt.Fprintf(&sb, "| Free packages | `%d` |\n", packageCount)
	fmt.Fprintf(&sb, "| Build time | `%s` |\n", buildElapsed.Round(time.Second))
	fmt.Fprintf(&sb, "| `passthru.tests` derivations | `%d` |\n", testCount)
	if testCount > 0 {
		fmt.Fprintf(&sb, "| Test time | `%s` |\n", testElapsed.Round(time.Second))
	}
	sb.WriteString("\n")
	return sb.String()
}

func appendStepSummary(path, content string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(content)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

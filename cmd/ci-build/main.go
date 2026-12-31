package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: ci-build <package|packages|nixos|push|pin|promote|sync-workflows|warmup|changes> [options] [args]")
		os.Exit(1)
	}

	subcommand := os.Args[1]
	var err error
	switch subcommand {
	case "package":
		err = runPackage(os.Args[2:])
	case "packages":
		err = runPackages(os.Args[2:])
	case "nixos":
		err = runNixos(os.Args[2:])
	case "push":
		err = runPush(os.Args[2:])
	case "pin":
		err = runPin(os.Args[2:])
	case "promote":
		err = runPromote(os.Args[2:])
	case "sync-workflows":
		err = runSyncWorkflows(os.Args[2:])
	case "sync-flake-lock":
		err = runSyncFlakeLock(os.Args[2:])
	case "sync-dprint-cache":
		err = runSyncDprintCache(os.Args[2:])
	case "resolve-pr-branch":
		err = runResolvePRBranch(os.Args[2:])
	case "count-commits":
		err = runCountCommits(os.Args[2:])
	case "sync-pr":
		err = runSyncPR(os.Args[2:])
	case "update-package":
		err = runUpdatePackage(os.Args[2:])
	case "update-container-base":
		err = runUpdateContainerBaseStep(os.Args[2:])
	case "container-check-no-personal-name":
		err = runContainerCheckNoPersonalName(os.Args[2:])
	case "container-compare-ghcr":
		err = runContainerCompareGHCR(os.Args[2:])
	case "container-push-ghcr":
		err = runContainerPushGHCR(os.Args[2:])
	case "container-inspect-package":
		err = runContainerInspectPackage(os.Args[2:])
	case "container-comment-pr":
		err = runContainerCommentPR(os.Args[2:])
	case "warmup":
		err = runWarmup(os.Args[2:])
	case "changes":
		err = runChanges(os.Args[2:], os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "Unknown subcommand: %s\nUsage: ci-build <package|packages|nixos|push|pin|promote|sync-workflows|warmup|changes> [options] [args]\n", subcommand)
		os.Exit(1)
	}
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func getCurrentNixSystem() (string, error) {
	cmd := exec.Command("nix", "eval", "--raw", "--impure", "--expr", "builtins.currentSystem")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("failed to detect current Nix system: %w", err)
	}
	system := strings.TrimSpace(out.String())
	if system == "" {
		return "", fmt.Errorf("current Nix system output was empty")
	}
	return system, nil
}

func parsePackageArgs(args []string) (pname string, arch string, skipTests bool, err error) {
	fs := flag.NewFlagSet("package", flag.ContinueOnError)
	archFlag := fs.String("arch", "", "Target system architecture (defaults to nix builtins.currentSystem)")
	skipTestsFlag := fs.Bool("skip-tests", false, "Skip running passthru.tests")

	// Normalize args so flags like --skip-tests work both before and after the package name
	// (e.g. `ci-build package zed-editor --skip-tests`).
	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") {
			flagArgs = append(flagArgs, arg)
			if (arg == "-arch" || arg == "--arch") && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		} else {
			posArgs = append(posArgs, arg)
		}
	}

	if err := fs.Parse(append(flagArgs, posArgs...)); err != nil {
		return "", "", false, err
	}
	if fs.NArg() < 1 {
		return "", "", false, fmt.Errorf("package name is required")
	}

	return fs.Arg(0), *archFlag, *skipTestsFlag, nil
}

func runPackage(args []string) error {
	pname, arch, skipTests, err := parsePackageArgs(args)
	if err != nil {
		return err
	}

	if arch == "" {
		detectedArch, err := getCurrentNixSystem()
		if err != nil {
			return err
		}
		arch = detectedArch
	}

	meta, err := evalPackageMeta(pname, arch)
	if err != nil {
		return fmt.Errorf("evaluating package metadata for %s: %w", pname, err)
	}
	isFree := meta.isFree

	buildTarget := packageBuildTarget(pname, meta.outputs)
	var outBuf bytes.Buffer
	buildArgs := []string{"build", "--no-update-lock-file", buildTarget, "--no-link", "--print-out-paths", "--no-keep-build-log", "--show-trace"}
	var buildEnv []string

	if !isFree {
		// Only unfree packages require --impure and NIXPKGS_ALLOW_UNFREE=1.
		buildArgs = append(buildArgs, "--impure")
		buildEnv = append(os.Environ(), "NIXPKGS_ALLOW_UNFREE=1")
	}

	buildCmd := exec.Command("nix", buildArgs...)
	if len(buildEnv) > 0 {
		buildCmd.Env = buildEnv
	}
	buildCmd.Stdout = io.MultiWriter(os.Stdout, &outBuf)
	buildCmd.Stderr = os.Stderr
	if err := buildCmd.Run(); err != nil {
		return err
	}

	outPaths := strings.Fields(outBuf.String())

	// Record built output paths before running passthru.tests so that when the
	// package derivation itself builds cleanly, its store path is cached even if
	// a later VM or integration test fails.
	if outPathsDir := os.Getenv("CI_BUILD_OUT_PATHS_DIR"); outPathsDir != "" {
		if !isFree {
			fmt.Printf("Skipping output path recording for unfree package: %s\n", pname)
		} else if err := recordOutPaths(outPathsDir, pname, outPaths); err != nil {
			return err
		}
	}

	if skipTests {
		fmt.Printf("Skipping tests for %s as requested.\n", pname)
	} else {
		testPaths, err := evalPackageTestPaths(pname, arch, isFree)
		if err != nil {
			return err
		}
		if len(testPaths) == 0 {
			fmt.Printf("No passthru.tests found for %s, skipping.\n", pname)
		} else {
			testTargets := packageTestBuildTargets(pname, arch, testPaths)
			testArgs := []string{"build", "--no-update-lock-file", "--no-link", "--no-keep-build-log", "--show-trace"}
			if !isFree {
				testArgs = append(testArgs, "--impure")
			}
			testArgs = append(testArgs, testTargets...)

			testCmd := exec.Command("nix", testArgs...)
			if !isFree {
				testCmd.Env = append(os.Environ(), "NIXPKGS_ALLOW_UNFREE=1")
			}
			testCmd.Stdout = os.Stdout
			testCmd.Stderr = os.Stderr
			if err := testCmd.Run(); err != nil {
				return err
			}
		}
	}

	if os.Getenv("CI_BUILD_OUT_PATHS_DIR") == "" {
		if err := maybePushToNiks3(pname, isFree, outPaths); err != nil {
			return err
		}
	}

	return nil
}

func gitRepoRoot() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", fmt.Errorf("failed to detect repository root: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

type packageMeta struct {
	isFree  bool
	outputs []string
}

func evalPackageMeta(pname string, arch string) (packageMeta, error) {
	repoRoot, err := gitRepoRoot()
	if err != nil {
		return packageMeta{}, err
	}

	target := fmt.Sprintf("%s#packages.%s.%s", repoRoot, arch, pname)
	applyExpr := `pkg: { license = pkg.meta.license or null; outputs = pkg.outputs or [ "out" ]; }`
	cmd := exec.Command("nix", "eval", "--no-update-lock-file", "--json", target, "--apply", applyExpr)
	out, err := cmd.Output()
	if err != nil {
		return packageMeta{}, fmt.Errorf("failed to evaluate metadata for %s: %w", pname, err)
	}

	var parsed struct {
		License any      `json:"license"`
		Outputs []string `json:"outputs"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return packageMeta{}, fmt.Errorf("parsing metadata for %s: %w", pname, err)
	}

	free, err := isLicenseValueFree(parsed.License)
	if err != nil {
		return packageMeta{}, fmt.Errorf("parsing license for %s: %w", pname, err)
	}
	return packageMeta{
		isFree:  free,
		outputs: parsed.Outputs,
	}, nil
}

// Why resolve passthru.tests via nix eval instead of passing `.#pkg.passthru.tests` to nix build?
// `nix build` rejects attribute sets and does not traverse `recurseForDerivations` like legacy `nix-build -A`.
// Collecting leaf derivation attribute paths here lets `nix build` run all tests without `flake-compat`.
const collectPackageTestPathsExpr = `pkg:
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
  tests = pkg.passthru.tests or null;
in
collect [ ] true tests`

func evalPackageTestPaths(pname string, arch string, isFree bool) ([][]string, error) {
	repoRoot, err := gitRepoRoot()
	if err != nil {
		return nil, err
	}

	target := fmt.Sprintf("%s#packages.%s.%s", repoRoot, arch, quoteNixAttrSegment(pname))
	evalArgs := []string{"eval", "--no-update-lock-file", "--json"}
	if !isFree {
		evalArgs = append(evalArgs, "--impure")
	}
	evalArgs = append(evalArgs, target, "--apply", collectPackageTestPathsExpr)

	cmd := exec.Command("nix", evalArgs...)
	if !isFree {
		cmd.Env = append(os.Environ(), "NIXPKGS_ALLOW_UNFREE=1")
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate passthru.tests for %s: %w", pname, err)
	}

	var paths [][]string
	if err := json.Unmarshal(out, &paths); err != nil {
		return nil, fmt.Errorf("parsing passthru.tests paths for %s: %w", pname, err)
	}
	return paths, nil
}

func packageTestBuildTargets(pname string, arch string, testPaths [][]string) []string {
	base := fmt.Sprintf(".#packages.%s.%s.passthru.tests", quoteNixAttrSegment(arch), quoteNixAttrSegment(pname))
	targets := make([]string, 0, len(testPaths))
	for _, path := range testPaths {
		if len(path) == 0 {
			targets = append(targets, base)
			continue
		}
		var b strings.Builder
		b.WriteString(base)
		for _, seg := range path {
			b.WriteByte('.')
			b.WriteString(quoteNixAttrSegment(seg))
		}
		targets = append(targets, b.String())
	}
	return targets
}

func quoteNixAttrSegment(seg string) string {
	if isPlainNixAttrSegment(seg) {
		return seg
	}
	var b strings.Builder
	b.Grow(len(seg) + 2)
	b.WriteByte('"')
	for i := range len(seg) {
		switch seg[i] {
		case '\\', '"':
			b.WriteByte('\\')
		}
		b.WriteByte(seg[i])
	}
	b.WriteByte('"')
	return b.String()
}

func isPlainNixAttrSegment(seg string) bool {
	if seg == "" {
		return false
	}
	for i := range len(seg) {
		c := seg[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isLetter {
				return false
			}
			continue
		}
		if !isLetter && !isDigit && c != '-' {
			return false
		}
	}
	return true
}

// Why not build `^*` (all outputs)?
// Outputs like `installedTests`, `dist`, or `remote_server` are not needed for downstream NixOS builds
// and would bloat the binary cache. Downstream buildInputs (e.g. ibus-mozc, gnome-shell) only require
// `dev` alongside the default output; without caching `dev`, Nix rebuilds the entire derivation downstream.
func packageBuildTarget(pname string, outputs []string) string {
	if len(outputs) == 0 || !slices.Contains(outputs, "dev") {
		return fmt.Sprintf(".#%s", pname)
	}
	defaultOut := outputs[0]
	if defaultOut == "dev" {
		return fmt.Sprintf(".#%s", pname)
	}
	return fmt.Sprintf(".#%s^%s,dev", pname, defaultOut)
}

func isPackageFree(pname string, arch string) (bool, error) {
	meta, err := evalPackageMeta(pname, arch)
	if err != nil {
		return false, err
	}
	return meta.isFree, nil
}

func isLicenseJSONFree(data []byte) (bool, error) {
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return false, err
	}
	return isLicenseValueFree(raw)
}

func isLicenseValueFree(v any) (bool, error) {
	switch val := v.(type) {
	case nil, string:
		return true, nil
	case map[string]any:
		if free, ok := val["free"]; ok {
			b, ok := free.(bool)
			if !ok {
				return false, fmt.Errorf("unexpected non-boolean free field: %T", free)
			}
			return b, nil
		}
		return true, nil
	case []any:
		for _, elem := range val {
			free, err := isLicenseValueFree(elem)
			if err != nil {
				return false, err
			}
			if !free {
				return false, nil
			}
		}
		return true, nil
	default:
		return false, fmt.Errorf("unexpected license JSON type: %T", v)
	}
}

func runNixos(args []string) error {
	fs := flag.NewFlagSet("nixos", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	if fs.NArg() < 1 {
		return fmt.Errorf("host name is required")
	}

	host := fs.Arg(0)

	buildTarget := fmt.Sprintf(".#nixosConfigurations.%s.config.system.build.toplevel", host)
	var outBuf bytes.Buffer
	buildCmd := exec.Command("nix", "build", "--no-update-lock-file", buildTarget, "--no-link", "--print-out-paths", "--no-keep-build-log", "--show-trace")
	buildCmd.Stdout = io.MultiWriter(os.Stdout, &outBuf)
	buildCmd.Stderr = os.Stderr

	if err := buildCmd.Run(); err != nil {
		return err
	}

	outPaths := strings.Fields(outBuf.String())
	if err := handleBuiltPaths(host, true, outPaths); err != nil {
		return err
	}

	return nil
}

func handleBuiltPaths(targetName string, isFree bool, outPaths []string) error {
	if outPathsDir := os.Getenv("CI_BUILD_OUT_PATHS_DIR"); outPathsDir != "" {
		if !isFree {
			fmt.Printf("Skipping output path recording for unfree package: %s\n", targetName)
			return nil
		}
		return recordOutPaths(outPathsDir, targetName, outPaths)
	}
	return maybePushToNiks3(targetName, isFree, outPaths)
}

func recordOutPaths(dir string, targetName string, outPaths []string) error {
	if len(outPaths) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating output paths directory %s: %w", dir, err)
	}
	f, err := os.CreateTemp(dir, "paths-*.txt")
	if err != nil {
		return fmt.Errorf("creating output paths file for %s: %w", targetName, err)
	}
	defer f.Close()

	content := strings.Join(outPaths, "\n") + "\n"
	if _, err := f.WriteString(content); err != nil {
		return fmt.Errorf("writing output paths for %s: %w", targetName, err)
	}
	fmt.Printf("Recorded %d output path(s) for %s\n", len(outPaths), targetName)
	return nil
}

func readRecordedOutPaths(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading output paths directory %s: %w", dir, err)
	}

	var paths []string
	seen := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", entry.Name(), err)
		}
		for field := range strings.FieldsSeq(string(data)) {
			if !seen[field] {
				seen[field] = true
				paths = append(paths, field)
			}
		}
	}
	return paths, nil
}

func isCacheableStorePath(path string) bool {
	// Exclude source tarballs, git clones, vendor directories, and large ISOs
	base := filepath.Base(path)
	if strings.HasSuffix(base, "-source") {
		return false
	}
	if strings.HasSuffix(base, "-vendor") {
		return false
	}
	if strings.HasSuffix(base, ".iso") {
		return false
	}
	if strings.HasSuffix(base, "nixpkgs.tar.gz") {
		return false
	}
	return true
}

func filterCacheablePaths(paths []string) []string {
	seen := make(map[string]bool)
	var filtered []string
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		if isCacheableStorePath(trimmed) {
			filtered = append(filtered, trimmed)
		}
	}
	return filtered
}

type pathInfoEntry struct {
	Signatures []string `json:"signatures"`
}

func filterUpstreamPaths(parsed map[string]pathInfoEntry) []string {
	var candidatePaths []string
	for p, info := range parsed {
		isUpstream := false
		for _, sig := range info.Signatures {
			if strings.HasPrefix(sig, "cache.nixos.org-1:") {
				isUpstream = true
				break
			}
		}
		if !isUpstream {
			candidatePaths = append(candidatePaths, p)
		}
	}
	sort.Strings(candidatePaths)
	return candidatePaths
}

// Query only top-level paths here. niks3 push walks closures itself and checks
// /api/present per root before uploading.
func queryPathInfoJSON(paths []string) ([]byte, error) {
	args := append([]string{"path-info", "--json-format", "1", "--json", "--"}, paths...)
	out, err := exec.Command("nix", args...).Output()
	if err == nil {
		return out, nil
	}
	// Fallback for older Nix versions without --json-format
	fallbackArgs := append([]string{"path-info", "--json", "--"}, paths...)
	return exec.Command("nix", fallbackArgs...).Output()
}

func getUncachedRootPaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	out, err := queryPathInfoJSON(paths)
	if err != nil {
		return nil, fmt.Errorf("failed to query path-info: %w", err)
	}
	var parsed map[string]pathInfoEntry
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse path-info json: %w", err)
	}
	candidates := filterUpstreamPaths(parsed)
	return filterCacheablePaths(candidates), nil
}

func maybePushToNiks3(targetName string, isFree bool, outPaths []string) error {
	if !isFree {
		fmt.Printf("Skipping niks3 push for unfree package: %s\n", targetName)
		return nil
	}

	serverURL := os.Getenv("NIKS3_SERVER_URL")
	if serverURL == "" {
		fmt.Printf("Skipping niks3 push for %s: NIKS3_SERVER_URL not set\n", targetName)
		return nil
	}

	if len(outPaths) == 0 {
		return fmt.Errorf("no output paths to push to niks3 for %s", targetName)
	}

	rootPaths, err := getUncachedRootPaths(outPaths)
	if err != nil {
		return fmt.Errorf("filtering root paths for %s: %w", targetName, err)
	}

	if len(rootPaths) == 0 {
		fmt.Printf("No cacheable paths found for %s, skipping niks3 push\n", targetName)
		return nil
	}

	authToken, err := getNiks3OIDCToken()
	if err != nil {
		return fmt.Errorf("getting niks3 OIDC token: %w", err)
	}
	tokenFile, err := os.CreateTemp("", "niks3-token-*")
	if err != nil {
		return fmt.Errorf("creating temp token file: %w", err)
	}
	defer os.Remove(tokenFile.Name())
	if _, err := tokenFile.WriteString(authToken); err != nil {
		return fmt.Errorf("writing temp token file: %w", err)
	}
	if err := tokenFile.Close(); err != nil {
		return fmt.Errorf("closing temp token file: %w", err)
	}
	tokenArgs := []string{"--auth-token-path", tokenFile.Name()}

	fmt.Printf("Pushing %s to niks3 (%d root paths)...\n", targetName, len(rootPaths))

	// Avoid --stdin here because niks3 StreamPusher reports upload failures as
	// JSON lines on stdout and still exits with status 0.
	niks3Bin, err := exec.LookPath("niks3")
	var pushCmd *exec.Cmd
	if err == nil {
		args := []string{"push", "--server-url", serverURL}
		args = append(args, tokenArgs...)
		args = append(args, "--")
		args = append(args, rootPaths...)
		pushCmd = exec.Command(niks3Bin, args...)
	} else {
		repoRoot, err := gitRepoRoot()
		if err != nil {
			return err
		}
		args := []string{"run", "--inputs-from", repoRoot, "nixpkgs#niks3", "--", "push", "--server-url", serverURL}
		args = append(args, tokenArgs...)
		args = append(args, "--")
		args = append(args, rootPaths...)
		pushCmd = exec.Command("nix", args...)
	}

	pushCmd.Stdout = os.Stdout
	pushCmd.Stderr = os.Stderr

	return pushCmd.Run()
}

func getNiks3OIDCToken() (string, error) {
	reqURL := os.Getenv("ACTIONS_ID_TOKEN_REQUEST_URL")
	reqToken := os.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN")
	if reqURL == "" || reqToken == "" {
		return "", errors.New("GitHub Actions OIDC environment variables (ACTIONS_ID_TOKEN_REQUEST_URL, ACTIONS_ID_TOKEN_REQUEST_TOKEN) are not set")
	}

	audience := os.Getenv("NIKS3_OIDC_AUDIENCE")
	if audience == "" {
		audience = "https://cache.kachick.dev"
	}

	// GitHub Actions OIDC endpoints can occasionally take over 10-15s to respond
	// under load or return temporary network errors. Retry up to 3 times with 30s timeout.
	return getOIDCTokenWithRetry(reqURL, reqToken, audience, 3, 2*time.Second, 30*time.Second)
}

func getOIDCTokenWithRetry(reqURL, reqToken, audience string, maxAttempts int, retryInterval, attemptTimeout time.Duration) (string, error) {
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
		token, err := fetchGHAOIDCToken(ctx, reqURL, reqToken, audience)
		cancel()
		if err == nil {
			return token, nil
		}
		lastErr = err
		if attempt < maxAttempts && retryInterval > 0 {
			time.Sleep(retryInterval)
		}
	}

	return "", fmt.Errorf("requesting OIDC token failed after %d attempts: %w", maxAttempts, lastErr)
}

func fetchGHAOIDCToken(ctx context.Context, reqURL, reqToken, audience string) (string, error) {
	u, err := url.Parse(reqURL)
	if err != nil {
		return "", fmt.Errorf("parsing ACTIONS_ID_TOKEN_REQUEST_URL: %w", err)
	}
	q := u.Query()
	q.Set("audience", audience)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", fmt.Errorf("creating OIDC request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+reqToken)

	client := newHTTPClient()
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("requesting OIDC token: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("OIDC endpoint returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var res struct {
		Value string `json:"value"`
	}
	if err := json.UnmarshalRead(resp.Body, &res); err != nil {
		return "", fmt.Errorf("decoding OIDC response: %w", err)
	}
	if res.Value == "" {
		return "", errors.New("OIDC response value is empty")
	}
	return res.Value, nil
}

func runPush(args []string) error {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	fromDir := fs.String("from-dir", "", "Directory containing recorded output path files")
	storePath := fs.String("store-path", "", "Single store path or profile symlink to push")
	pinName := fs.String("pin", "", "Name of the pin to create for the pushed store path")
	pinFlakeAttr := fs.String("pin-flake-attr", "", "Flake attribute to evaluate and pin after pushing closures")
	if err := fs.Parse(args); err != nil {
		return err
	}

	rawPaths := fs.Args()
	if *storePath != "" {
		rawPaths = append(rawPaths, *storePath)
	}

	if *fromDir == "" && len(rawPaths) == 0 && *pinFlakeAttr == "" {
		return fmt.Errorf("at least one path or --from-dir is required")
	}
	if *fromDir != "" && *pinName != "" && *pinFlakeAttr == "" {
		return errors.New("--pin cannot be used with --from-dir without --pin-flake-attr")
	}
	if *fromDir == "" && len(rawPaths) > 1 && *pinName != "" && *pinFlakeAttr == "" {
		return errors.New("--pin requires exactly one store path")
	}

	var recordedPaths []string
	if *fromDir != "" {
		var err error
		recordedPaths, err = readRecordedOutPaths(*fromDir)
		if err != nil {
			return err
		}
		if len(recordedPaths) == 0 {
			fmt.Printf("No recorded output paths found in %s, skipping niks3 push\n", *fromDir)
			if *pinFlakeAttr == "" || *pinName == "" {
				return nil
			}
		}
	}

	cleanupTailscale, err := connectTailscaleFromEnv(context.Background())
	if err != nil {
		return err
	}
	defer cleanupTailscale()

	if *fromDir != "" {
		if len(recordedPaths) > 0 {
			if err := maybePushToNiks3("recorded-paths", true, recordedPaths); err != nil {
				return err
			}
		}
	} else if len(rawPaths) > 0 {
		paths := make([]string, 0, len(rawPaths))
		for _, rawPath := range rawPaths {
			resolved, err := resolveStorePath(rawPath)
			if err != nil {
				return err
			}
			paths = append(paths, resolved)
		}

		if err := maybePushToNiks3("manual-push", true, paths); err != nil {
			return err
		}

		if *pinName != "" && *pinFlakeAttr == "" {
			if err := createPinFromEnv(*pinName, paths[0]); err != nil {
				return err
			}
		}
	}

	if *pinFlakeAttr != "" && *pinName != "" {
		return pinEvaluatedFlakeAttr(*pinName, *pinFlakeAttr, evalFlakeAttrRaw, os.Stat, createPinFromEnv)
	}

	return nil
}

func evalFlakeAttrRaw(attr string) (string, error) {
	out, err := exec.Command("nix", "eval", "--no-update-lock-file", "--raw", attr).Output()
	if err != nil {
		return "", fmt.Errorf("evaluating flake attribute %s: %w", attr, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func createPinFromEnv(pinName, storePath string) error {
	serverURL := os.Getenv("NIKS3_SERVER_URL")
	if serverURL == "" {
		return errors.New("NIKS3_SERVER_URL not set")
	}
	token, err := getNiks3OIDCToken()
	if err != nil {
		return fmt.Errorf("getting OIDC token for pin: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return createPin(ctx, serverURL, token, pinName, storePath)
}

func pinEvaluatedFlakeAttr(
	pinName, flakeAttr string,
	evalAttr func(string) (string, error),
	stat func(string) (os.FileInfo, error),
	pinFn func(name, path string) error,
) error {
	targetPath, err := evalAttr(flakeAttr)
	if err != nil {
		return err
	}
	if _, err := stat(targetPath); err != nil {
		if os.IsNotExist(err) {
			fmt.Printf("Skipping pin %q: target path %q is not built in local store\n", pinName, targetPath)
			return nil
		}
		return fmt.Errorf("checking pin target %s: %w", targetPath, err)
	}
	return pinFn(pinName, targetPath)
}

func runPin(args []string) error {
	fs := flag.NewFlagSet("pin", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("pin name and store path are required (usage: ci-build pin <name> <store-path>)")
	}

	pinName := fs.Arg(0)
	storePath := fs.Arg(1)

	serverURL := os.Getenv("NIKS3_SERVER_URL")
	if serverURL == "" {
		return errors.New("NIKS3_SERVER_URL not set")
	}

	token, err := getNiks3OIDCToken()
	if err != nil {
		return fmt.Errorf("getting OIDC token for pin: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	return createPin(ctx, serverURL, token, pinName, storePath)
}

func createPin(ctx context.Context, serverURL, token, pinName, rawStorePath string) error {
	storePath, err := resolveStorePath(rawStorePath)
	if err != nil {
		return fmt.Errorf("resolving store path %q: %w", rawStorePath, err)
	}

	u := fmt.Sprintf("%s/api/pins/%s", strings.TrimRight(serverURL, "/"), url.PathEscape(pinName))
	payload, err := json.Marshal(map[string]string{"store_path": storePath})
	if err != nil {
		return fmt.Errorf("marshaling pin request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("creating pin request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	client := newHTTPClient()
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("requesting create pin: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("create pin returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	fmt.Printf("Created pin %q for %s\n", pinName, storePath)
	return nil
}

func resolveStorePath(path string) (string, error) {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolving home directory: %w", err)
		}
		path = filepath.Join(home, path[2:])
	}

	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		path = resolved
	} else if errors.Is(err, os.ErrNotExist) {
		// If the target doesn't exist on disk (e.g. in unit tests or mocked paths),
		// fall back to reading the symlink target directly.
		if target, readErr := os.Readlink(path); readErr == nil {
			path = target
		}
	} else {
		return "", fmt.Errorf("evaluating symlinks for %s: %w", path, err)
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("getting absolute path for %s: %w", path, err)
	}
	cleanPath := filepath.ToSlash(abs)
	idx := strings.Index(cleanPath, "/nix/store/")
	if idx == -1 {
		return "", fmt.Errorf("store path must start with /nix/store/, got: %s", cleanPath)
	}
	return cleanPath[idx:], nil
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Transport:     nil,
		CheckRedirect: nil,
		Jar:           nil,
		Timeout:       0,
	}
}

func runWarmup(args []string) error {
	fs := flag.NewFlagSet("warmup", flag.ContinueOnError)
	archFlag := fs.String("arch", "", "Target system architecture (defaults to nix builtins.currentSystem)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	target := "packages"
	if fs.NArg() > 0 {
		target = fs.Arg(0)
	}

	arch := *archFlag
	if arch == "" {
		detectedArch, err := getCurrentNixSystem()
		if err != nil {
			return err
		}
		arch = detectedArch
	}

	repoRoot, err := gitRepoRoot()
	if err != nil {
		return err
	}

	switch target {
	case "packages":
		fmt.Println("Warming up Nix packages evaluation...")
		evalTarget := fmt.Sprintf("%s#packages.%s", repoRoot, arch)
		evalCmd := exec.Command("nix", "eval", "--no-update-lock-file", evalTarget, "--apply", "builtins.attrNames")
		evalCmd.Stdout = os.Stdout
		evalCmd.Stderr = os.Stderr
		if err := evalCmd.Run(); err != nil {
			return fmt.Errorf("evaluating flake packages: %w", err)
		}

		// Use an upstream nixpkgs package instead of a local package (e.g. git-x)
		// so warmup pulls cached store paths without building local code twice.
		fmt.Println("Warming up common store paths with upstream baseline package (nixpkgs#go)...")
		buildTarget := fmt.Sprintf("nixpkgs#legacyPackages.%s.go", arch)
		buildCmd := exec.Command("nix", "build", "--no-update-lock-file", "--inputs-from", repoRoot, buildTarget, "--no-link", "--no-keep-build-log")
		buildCmd.Stdout = os.Stdout
		buildCmd.Stderr = os.Stderr
		if err := buildCmd.Run(); err != nil {
			return fmt.Errorf("building baseline package: %w", err)
		}

	case "nixos":
		fmt.Println("Warming up NixOS configurations evaluation...")
		evalTarget := fmt.Sprintf("%s#nixosConfigurations", repoRoot)
		evalCmd := exec.Command(
			"nix", "eval", "--no-update-lock-file", evalTarget, "--apply",
			"configs: [ configs.desktop-free.config.system.build.toplevel.drvPath configs.wsl.config.system.build.toplevel.drvPath ]",
		)
		evalCmd.Stdout = os.Stdout
		evalCmd.Stderr = os.Stderr
		if err := evalCmd.Run(); err != nil {
			return fmt.Errorf("evaluating nixos configurations: %w", err)
		}

	default:
		return fmt.Errorf("unknown warmup target: %s (supported: packages, nixos)", target)
	}

	fmt.Printf("Warmup for %s completed successfully.\n", target)
	return nil
}

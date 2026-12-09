package repocheck

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kachick/dotfiles/cmd/lint/internal/fileutils"
)

func RunAll(root string) error {
	return errors.Join(
		CheckWorkflowPaths(root),
		CheckGoAndDprintVersions(root),
		CheckByNamePrefixes(root),
		CheckZizmorIgnores(root),
		CheckBashHeaders(root),
		CheckFlakeRenovateTracking(root),
	)
}

func CheckWorkflowPaths(root string) error {
	workflowPath := filepath.Join(root, ".github", "workflows", "nix.yml")
	out, err := exec.Command("yq", "--output-format=json", ".on", workflowPath).Output()
	if err != nil {
		return fmt.Errorf("running yq on %s: %w", workflowPath, err)
	}
	return checkWorkflowPathsJSON(out)
}

func checkWorkflowPathsJSON(data []byte) error {
	var on struct {
		Push struct {
			Paths []string `json:"paths"`
		} `json:"push"`
		PullRequest struct {
			Paths []string `json:"paths"`
		} `json:"pull_request"`
	}
	if err := json.Unmarshal(data, &on); err != nil {
		return fmt.Errorf("parsing nix.yml .on JSON: %w", err)
	}
	if len(on.Push.Paths) == 0 || len(on.PullRequest.Paths) == 0 {
		return errors.New("nix.yml on.push.paths and on.pull_request.paths must both be non-empty")
	}
	if !slices.Equal(on.Push.Paths, on.PullRequest.Paths) {
		return fmt.Errorf(
			"nix.yml on.push.paths and on.pull_request.paths differ:\n  push: %v\n  pull_request: %v",
			on.Push.Paths,
			on.PullRequest.Paths,
		)
	}
	return nil
}

type dprintConfig struct {
	Gofumpt struct {
		LangVersion string `json:"langVersion"`
	} `json:"gofumpt"`
	Plugins []string `json:"plugins"`
}

func CheckGoAndDprintVersions(root string) error {
	rootGoFull, rootGoMinor, err := parseGoModVersion(filepath.Join(root, "go.mod"))
	if err != nil {
		return err
	}

	var errs []error

	winitGoFull, _, err := parseGoModVersion(filepath.Join(root, "cmd", "winit-reg", "go.mod"))
	if err != nil {
		errs = append(errs, err)
	} else if winitGoFull != rootGoFull {
		errs = append(errs, fmt.Errorf("cmd/winit-reg/go.mod has go %s, want %s (from go.mod)", winitGoFull, rootGoFull))
	}

	rootDprint, err := loadDprintConfig(filepath.Join(root, "dprint.jsonc"))
	if err != nil {
		errs = append(errs, err)
	} else {
		wantLangVersion := "go" + rootGoMinor
		if rootDprint.Gofumpt.LangVersion != wantLangVersion {
			errs = append(errs, fmt.Errorf("dprint.jsonc gofumpt.langVersion is %q, want %q (from go.mod)", rootDprint.Gofumpt.LangVersion, wantLangVersion))
		}
	}

	globalDprint, err := loadDprintConfig(filepath.Join(root, "config", "dprint", "dprint.jsonc"))
	if err != nil {
		errs = append(errs, err)
	} else {
		errs = append(errs, validateGlobalDprintPlugins(globalDprint.Plugins)...)
		errs = append(errs, checkGlobalDprintHashesSync(root, globalDprint.Plugins)...)
	}

	if rootDprint != nil && globalDprint != nil {
		errs = append(errs, compareCommonDprintPlugins(rootDprint.Plugins, globalDprint.Plugins)...)
	}

	return errors.Join(errs...)
}

func parseGoModVersion(path string) (full string, minor string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("reading %s: %w", path, err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 && fields[0] == "go" {
			full = fields[1]
			parts := strings.Split(full, ".")
			if len(parts) < 2 {
				return "", "", fmt.Errorf("%s: invalid go version %q", path, full)
			}
			return full, parts[0] + "." + parts[1], nil
		}
	}
	return "", "", fmt.Errorf("%s: go directive not found", path)
}

func loadDprintConfig(path string) (*dprintConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var cfg dprintConfig
	if err := json.Unmarshal(stripJSONCComments(data), &cfg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return &cfg, nil
}

func stripJSONCComments(src []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(src))

	inString := false
	escaped := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inString {
			out.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}

		if c == '"' {
			inString = true
			out.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}
				if i < len(src) {
					out.WriteByte('\n')
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				i++
				continue
			}
		}
		out.WriteByte(c)
	}
	return out.Bytes()
}

var pinnedNpmPluginRe = regexp.MustCompile(`^npm:(@[^/@\s]+/)?[^/@\s]+@[^/@\s]+$`)

// Why restrict config/dprint/dprint.jsonc to version-pinned npm: plugins?
// Legacy URL plugins compile directly into CPU-specific .cwasm files without leaving raw
// .wasm files under cache/npm, so they cannot be cached with a stable hash in
// pkgs/by-name/dp/dprint-global-plugin-cache.
func validateGlobalDprintPlugins(plugins []string) []error {
	if len(plugins) == 0 {
		return []error{errors.New("config/dprint/dprint.jsonc: plugins must not be empty")}
	}
	var errs []error
	for _, spec := range plugins {
		if !pinnedNpmPluginRe.MatchString(spec) {
			errs = append(errs, fmt.Errorf(
				"config/dprint/dprint.jsonc: plugin %q must be a version-pinned npm: specifier (e.g. npm:@dprint/json@0.26.0) for offline cache seeding",
				spec,
			))
		}
	}
	return errs
}

func checkGlobalDprintHashesSync(root string, plugins []string) []error {
	hashesPath := filepath.Join(root, "pkgs", "by-name", "dp", "dprint-global-plugin-cache", "hashes.json")
	data, err := os.ReadFile(hashesPath)
	if err != nil {
		return []error{fmt.Errorf("reading %s: %w", hashesPath, err)}
	}
	var hashes map[string]string
	if err := json.Unmarshal(data, &hashes); err != nil {
		return []error{fmt.Errorf("parsing %s: %w", hashesPath, err)}
	}

	want := make(map[string]bool, len(plugins))
	var errs []error
	for _, spec := range plugins {
		want[spec] = true
		hash, ok := hashes[spec]
		if !ok {
			errs = append(errs, fmt.Errorf(
				"pkgs/by-name/dp/dprint-global-plugin-cache/hashes.json is missing hash for %s (run `go run ./cmd/ci-build sync-dprint-cache --local`)",
				spec,
			))
			continue
		}
		if !strings.HasPrefix(hash, "sha256-") {
			errs = append(errs, fmt.Errorf(
				"pkgs/by-name/dp/dprint-global-plugin-cache/hashes.json has invalid SRI hash %q for %s",
				hash, spec,
			))
		}
	}

	var extra []string
	for spec := range hashes {
		if !want[spec] {
			extra = append(extra, spec)
		}
	}
	slices.Sort(extra)
	for _, spec := range extra {
		errs = append(errs, fmt.Errorf(
			"pkgs/by-name/dp/dprint-global-plugin-cache/hashes.json has unused entry %s (run `go run ./cmd/ci-build sync-dprint-cache --local`)",
			spec,
		))
	}
	return errs
}

func parsePluginSpecs(plugins []string) map[string]string {
	m := make(map[string]string, len(plugins))
	for _, spec := range plugins {
		idx := strings.LastIndex(spec, "@")
		if idx <= 0 || idx == len(spec)-1 {
			continue
		}
		m[spec[:idx]] = spec[idx+1:]
	}
	return m
}

func compareCommonDprintPlugins(rootPlugins, globalPlugins []string) []error {
	rootMap := parsePluginSpecs(rootPlugins)
	globalMap := parsePluginSpecs(globalPlugins)

	var names []string
	for name := range rootMap {
		if _, ok := globalMap[name]; ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	var errs []error
	for _, name := range names {
		if rootMap[name] != globalMap[name] {
			errs = append(errs, fmt.Errorf(
				"dprint plugin %s version mismatch: dprint.jsonc has %s, config/dprint/dprint.jsonc has %s",
				name, rootMap[name], globalMap[name],
			))
		}
	}
	return errs
}

func CheckByNamePrefixes(root string) error {
	byNameDir := filepath.Join(root, "pkgs", "by-name")
	prefixes, err := os.ReadDir(byNameDir)
	if err != nil {
		return fmt.Errorf("reading %s: %w", byNameDir, err)
	}

	var errs []error
	for _, prefixEntry := range prefixes {
		if !prefixEntry.IsDir() {
			continue
		}
		prefix := prefixEntry.Name()
		pkgEntries, err := os.ReadDir(filepath.Join(byNameDir, prefix))
		if err != nil {
			errs = append(errs, fmt.Errorf("reading %s/%s: %w", byNameDir, prefix, err))
			continue
		}
		for _, pkgEntry := range pkgEntries {
			if !pkgEntry.IsDir() {
				continue
			}
			pname := pkgEntry.Name()
			wantPrefix := expectedByNamePrefix(pname)
			if prefix != wantPrefix {
				errs = append(errs, fmt.Errorf("pkgs/by-name/%s/%s should be under prefix %q", prefix, pname, wantPrefix))
			}
			pkgNix := filepath.Join(byNameDir, prefix, pname, "package.nix")
			if _, err := os.Stat(pkgNix); err != nil {
				errs = append(errs, fmt.Errorf("pkgs/by-name/%s/%s is missing package.nix", prefix, pname))
			}
		}
	}
	return errors.Join(errs...)
}

func expectedByNamePrefix(pname string) string {
	lower := strings.ToLower(pname)
	if len(lower) <= 2 {
		return lower
	}
	return lower[:2]
}

var (
	zizmorIgnoreCommentRe = regexp.MustCompile(`(?i)#[^\n]*\bzizmor\s*:\s*ignore\b`)
	allowedZizmorIgnoreRe = regexp.MustCompile(`^\s*uses:\s+['"]?kachick/workflows/[^\s'"]+['"]?\s+#\s*zizmor:\s*ignore\[unpinned-uses\]\s*$`)
)

// CheckZizmorIgnores rejects zizmor config files and any inline zizmor ignore
// comment except unpinned-uses on kachick/workflows reusable workflow calls.
func CheckZizmorIgnores(root string) error {
	var errs []error

	for _, rel := range []string{
		"zizmor.yml",
		"zizmor.yaml",
		".zizmor.yml",
		".zizmor.yaml",
		filepath.Join(".github", "zizmor.yml"),
		filepath.Join(".github", "zizmor.yaml"),
	} {
		if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
			errs = append(errs, fmt.Errorf("zizmor config file %s is not allowed", rel))
		}
	}

	githubDir := filepath.Join(root, ".github")
	if _, err := os.Stat(githubDir); errors.Is(err, os.ErrNotExist) {
		return errors.Join(errs...)
	}

	walkErr := filepath.WalkDir(githubDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".yml" && ext != ".yaml" {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, fmt.Errorf("reading %s: %w", path, err))
			return nil
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}

		lineNum := 0
		for line := range strings.SplitSeq(string(data), "\n") {
			lineNum++
			if !zizmorIgnoreCommentRe.MatchString(line) {
				continue
			}
			if !allowedZizmorIgnoreRe.MatchString(line) {
				errs = append(errs, fmt.Errorf(
					"%s:%d: disallowed zizmor ignore (only unpinned-uses on kachick/workflows is allowed): %s",
					rel, lineNum, strings.TrimSpace(line),
				))
			}
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, fmt.Errorf("walking %s: %w", githubDir, walkErr))
	}

	return errors.Join(errs...)
}

var shellcheckShellDirectiveRe = regexp.MustCompile(`^\s*#\s*shellcheck\b.*\bshell=`)

// CheckBashHeaders enforces `.bash` file header rules:
//   - No `# shellcheck shell=...` directives (`.bash` extension already tells shellcheck the shell,
//     and files joined or sourced via Nix should not carry extra directives).
//   - Only directly run `scripts/*.bash` files may (and must) start with a shebang.
func CheckBashHeaders(root string) error {
	walker, err := fileutils.GetWalkerIn(root)
	if err != nil {
		return fmt.Errorf("walking %s: %w", root, err)
	}

	var errs []error
	for _, path := range walker.GetAllBash() {
		if filepath.Ext(path) != ".bash" {
			continue
		}

		data, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, fmt.Errorf("reading %s: %w", path, err))
			continue
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		slashRel := filepath.ToSlash(rel)

		content := string(data)
		firstLine, _, _ := strings.Cut(content, "\n")
		hasShebang := strings.HasPrefix(firstLine, "#!")
		inScripts := strings.HasPrefix(slashRel, "scripts/")

		if inScripts && !hasShebang {
			errs = append(errs, fmt.Errorf("%s: scripts/*.bash must start with a shebang", slashRel))
		} else if !inScripts && hasShebang {
			errs = append(errs, fmt.Errorf("%s:1: shebang is only allowed in scripts/*.bash", slashRel))
		}

		lineNum := 0
		for line := range strings.SplitSeq(content, "\n") {
			lineNum++
			if shellcheckShellDirectiveRe.MatchString(line) {
				errs = append(errs, fmt.Errorf(
					"%s:%d: disallowed shellcheck shell= directive (the .bash extension is enough): %s",
					slashRel, lineNum, strings.TrimSpace(line),
				))
			}
		}
	}

	return errors.Join(errs...)
}

type renovateConfig struct {
	CustomManagers []struct {
		CustomType          string   `json:"customType"`
		ManagerFilePatterns []string `json:"managerFilePatterns"`
		MatchStrings        []string `json:"matchStrings"`
	} `json:"customManagers"`
}

var (
	hexSHA40Re = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	hasDigitRe = regexp.MustCompile(`[0-9]`)
)

// CheckFlakeRenovateTracking verifies that .github/renovate.jsonc defines valid RE2
// customManagers for flake.nix and that every tag-pinned flake input URL is matched.
// Renovate's built-in nix manager ignores non-nixpkgs tags, so missing coverage here
// would silently stop updates for newly added tag-pinned inputs.
func CheckFlakeRenovateTracking(root string) error {
	renovatePath := filepath.Join(root, ".github", "renovate.jsonc")
	renovateRaw, err := os.ReadFile(renovatePath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", renovatePath, err)
	}

	var cfg renovateConfig
	if err := json.Unmarshal(stripJSONCComments(renovateRaw), &cfg); err != nil {
		return fmt.Errorf("parsing %s: %w", renovatePath, err)
	}

	var matchers []*regexp.Regexp
	var errs []error
	for _, cm := range cfg.CustomManagers {
		if cm.CustomType != "regex" {
			continue
		}
		targetsFlake := false
		for _, p := range cm.ManagerFilePatterns {
			if strings.Contains(p, "flake") {
				targetsFlake = true
				break
			}
		}
		if !targetsFlake {
			continue
		}
		for _, pattern := range cm.MatchStrings {
			goPattern := strings.ReplaceAll(pattern, "(?<", "(?P<")
			re, err := regexp.Compile(goPattern)
			if err != nil {
				errs = append(errs, fmt.Errorf(".github/renovate.jsonc: invalid RE2 flake regex %q: %w", pattern, err))
				continue
			}
			if re.SubexpIndex("depName") < 0 || re.SubexpIndex("currentValue") < 0 {
				errs = append(errs, fmt.Errorf(".github/renovate.jsonc: flake regex %q must capture depName and currentValue", pattern))
				continue
			}
			matchers = append(matchers, re)
		}
	}

	if len(matchers) == 0 && len(errs) == 0 {
		return errors.New(".github/renovate.jsonc: missing customManagers regex for flake.nix tag-pinned inputs")
	}

	flakePath := filepath.Join(root, "flake.nix")
	flakeRaw, err := os.ReadFile(flakePath)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("reading %s: %w", flakePath, err))...)
	}

	// Parse flake.nix via `iets parse --json` instead of regex so comments,
	// multi-line bindings, nested attrsets, and non-inputs blocks are handled accurately.
	flakeAST, err := parseNixFile(flakePath)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}

	for _, u := range extractFlakeInputURLs(flakeAST, flakeRaw) {
		if !isTagPinnedFlakeURL(u.rawURL) {
			continue
		}
		if !matchesAnyFlakeRenovateMatcher(u.quoted, matchers) {
			errs = append(errs, fmt.Errorf(
				"flake.nix:%d: tag-pinned input URL %s is not matched by .github/renovate.jsonc customManagers",
				u.line, u.quoted,
			))
		}
	}

	return errors.Join(errs...)
}

func isTagPinnedFlakeURL(rawURL string) bool {
	if strings.Contains(rawURL, "/refs/tags/") {
		return true
	}
	rest, ok := strings.CutPrefix(rawURL, "github:")
	if !ok {
		return false
	}
	if idx := strings.IndexAny(rest, "?#"); idx >= 0 {
		rest = rest[:idx]
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 3 {
		return false
	}
	ref := parts[2]
	if hexSHA40Re.MatchString(ref) {
		return false
	}
	if strings.HasPrefix(ref, "nixos-") || strings.HasPrefix(ref, "release-") {
		return false
	}
	return hasDigitRe.MatchString(ref)
}

func matchesAnyFlakeRenovateMatcher(quoted string, matchers []*regexp.Regexp) bool {
	for _, re := range matchers {
		m := re.FindStringSubmatch(quoted)
		if m == nil {
			continue
		}
		depIdx := re.SubexpIndex("depName")
		verIdx := re.SubexpIndex("currentValue")
		if depIdx >= 0 && verIdx >= 0 && m[depIdx] != "" && m[verIdx] != "" {
			return true
		}
	}
	return false
}

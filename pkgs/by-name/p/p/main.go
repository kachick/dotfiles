package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const (
	nixpkgsPathEnv = "P_NIXPKGS_PATH"
	configPathEnv  = "P_CONFIG"
)

type sourcesFile struct {
	Sources []sourceEntry `json:"sources"`
}

type sourceEntry struct {
	Name            string   `json:"name"`
	Flake           string   `json:"flake"`
	OverrideNixpkgs bool     `json:"overrideNixpkgs"`
	Packages        []string `json:"packages"`
}

type packageSource struct {
	name            string
	flake           string
	overrideNixpkgs bool
	pkgs            map[string]struct{}
}

type config struct {
	nixpkgsPath string
	sources     []packageSource
	sourceByKey map[string]packageSource
}

type invocation struct {
	binary string
	args   []string
	env    []string
}

type parsedArgs struct {
	useNixShell bool
	showHelp    bool
	packages    []string
	command     []string
	hasDashDash bool
}

func loadConfig(getenv func(string) string, userHomeDir func() (string, error)) (config, error) {
	cfg := config{
		nixpkgsPath: strings.TrimSpace(getenv(nixpkgsPathEnv)),
		sourceByKey: make(map[string]packageSource),
	}

	configPath, explicit, err := resolveSourcesConfigPath(getenv, userHomeDir)
	if err != nil {
		return config{}, err
	}
	if configPath == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		if !explicit && errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return config{}, fmt.Errorf("reading %s: %w", configPath, err)
	}

	sources, sourceByKey, err := parseSourcesJSON(data, configPath)
	if err != nil {
		return config{}, err
	}
	cfg.sources = sources
	cfg.sourceByKey = sourceByKey
	return cfg, nil
}

func resolveSourcesConfigPath(getenv func(string) string, userHomeDir func() (string, error)) (path string, explicit bool, err error) {
	if p := strings.TrimSpace(getenv(configPathEnv)); p != "" {
		return p, true, nil
	}
	if xdg := strings.TrimSpace(getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "p", "sources.json"), false, nil
	}
	home, err := userHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", false, nil
	}
	return filepath.Join(home, ".config", "p", "sources.json"), false, nil
}

func parseSourcesJSON(data []byte, path string) ([]packageSource, map[string]packageSource, error) {
	var raw sourcesFile
	if err := json.Unmarshal(data, &raw, json.RejectUnknownMembers(true)); err != nil {
		return nil, nil, fmt.Errorf("parsing %s: %w", path, err)
	}

	sources := make([]packageSource, 0, len(raw.Sources))
	byKey := make(map[string]packageSource, len(raw.Sources))
	for i, entry := range raw.Sources {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			return nil, nil, fmt.Errorf("%s: sources[%d].name must not be empty", path, i)
		}
		if name == "nixpkgs" {
			return nil, nil, fmt.Errorf("%s: sources[%d].name %q is reserved", path, i, name)
		}
		if strings.Contains(name, ".") {
			return nil, nil, fmt.Errorf("%s: sources[%d].name %q must not contain '.'", path, i, name)
		}
		if _, dup := byKey[name]; dup {
			return nil, nil, fmt.Errorf("%s: duplicate source name %q", path, name)
		}

		flake := strings.TrimSpace(entry.Flake)
		if flake == "" {
			return nil, nil, fmt.Errorf("%s: sources[%d].flake must not be empty", path, i)
		}
		if strings.Contains(flake, "#") {
			return nil, nil, fmt.Errorf("%s: sources[%d].flake %q must not contain '#'", path, i, flake)
		}

		pkgSet := make(map[string]struct{}, len(entry.Packages))
		for j, rawPkg := range entry.Packages {
			pkg := strings.TrimSpace(rawPkg)
			if pkg == "" {
				return nil, nil, fmt.Errorf("%s: sources[%d].packages[%d] must not be empty", path, i, j)
			}
			pkgSet[pkg] = struct{}{}
		}

		src := packageSource{
			name:            name,
			flake:           flake,
			overrideNixpkgs: entry.OverrideNixpkgs,
			pkgs:            pkgSet,
		}
		sources = append(sources, src)
		byKey[name] = src
	}

	return sources, byKey, nil
}

func parseArgs(args []string) (parsedArgs, error) {
	var parsed parsedArgs
	for _, arg := range args {
		if parsed.hasDashDash {
			parsed.command = append(parsed.command, arg)
			continue
		}
		switch arg {
		case "--":
			parsed.hasDashDash = true
		case "--nix-shell":
			parsed.useNixShell = true
		case "--help", "-h":
			parsed.showHelp = true
			return parsed, nil
		default:
			if strings.HasPrefix(arg, "-") {
				return parsed, fmt.Errorf("unknown flag: %s", arg)
			}
			parsed.packages = append(parsed.packages, arg)
		}
	}

	if len(parsed.packages) == 0 {
		return parsed, fmt.Errorf("Usage: p [--nix-shell] <package>... [-- <command> [arg]...]")
	}
	if parsed.hasDashDash && len(parsed.command) == 0 {
		return parsed, fmt.Errorf("Missing command after --")
	}
	return parsed, nil
}

func printHelp(w *os.File) {
	fmt.Fprintln(w, "Usage: p [--nix-shell] <package>... [-- <command> [arg]...]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Run a shell or command with packages from nixpkgs and optional flake sources.")
	fmt.Fprintln(w, "Configured sources (from $P_CONFIG or $XDG_CONFIG_HOME/p/sources.json) take")
	fmt.Fprintln(w, "priority over nixpkgs on name conflicts.")
	fmt.Fprintln(w, "Use nixpkgs.<name> or <source>.<name> to pick a source explicitly.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Options:")
	fmt.Fprintln(w, "  --nix-shell  Use nix-shell --packages instead of nix shell (for dev libraries and shellHook)")
	fmt.Fprintln(w, "  --help, -h   Show this help message")
}

func (c config) resolveForNixShell(spec string) (installable string, overrideNixpkgs bool, err error) {
	if name, ok := strings.CutPrefix(spec, "nixpkgs."); ok {
		if name == "" {
			return "", false, fmt.Errorf("empty package name after nixpkgs.: %s", spec)
		}
		return fmt.Sprintf("path:%s#%s", c.nixpkgsPath, name), false, nil
	}

	if prefix, name, hasDot := strings.Cut(spec, "."); hasDot {
		if src, exists := c.sourceByKey[prefix]; exists {
			if name == "" {
				return "", false, fmt.Errorf("empty package name after %s.: %s", prefix, spec)
			}
			if _, ok := src.pkgs[name]; !ok {
				return "", false, fmt.Errorf("unknown %s package: %s", prefix, name)
			}
			return fmt.Sprintf("%s#%s", src.flake, name), src.overrideNixpkgs, nil
		}
	}

	for _, src := range c.sources {
		if _, ok := src.pkgs[spec]; ok {
			return fmt.Sprintf("%s#%s", src.flake, spec), src.overrideNixpkgs, nil
		}
	}

	return fmt.Sprintf("path:%s#%s", c.nixpkgsPath, spec), false, nil
}

func (c config) resolveForLegacyNixShell(spec string) (string, error) {
	if name, ok := strings.CutPrefix(spec, "nixpkgs."); ok {
		if name == "" {
			return "", fmt.Errorf("empty package name after nixpkgs.: %s", spec)
		}
		return name, nil
	}

	if prefix, _, hasDot := strings.Cut(spec, "."); hasDot {
		if _, exists := c.sourceByKey[prefix]; exists {
			return "", fmt.Errorf("package %q is from source %q and is not supported with --nix-shell; run without --nix-shell", spec, prefix)
		}
	}

	for _, src := range c.sources {
		if _, ok := src.pkgs[spec]; ok {
			return "", fmt.Errorf("package %q is from source %q and is not supported with --nix-shell; run without --nix-shell", spec, src.name)
		}
	}

	return spec, nil
}

func shellQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

func pickShell(lookPath func(string) (string, error)) string {
	if _, err := lookPath("zsh"); err == nil {
		return "zsh"
	}
	return "bash"
}

func withEnv(baseEnv []string, key, value string) []string {
	prefix := key + "="
	env := make([]string, 0, len(baseEnv)+1)
	for _, entry := range baseEnv {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		env = append(env, entry)
	}
	return append(env, prefix+value)
}

func buildInvocation(cfg config, parsed parsedArgs, baseEnv []string, lookPath func(string) (string, error)) (invocation, error) {
	if cfg.nixpkgsPath == "" {
		return invocation{}, fmt.Errorf("%s is not set", nixpkgsPathEnv)
	}

	if parsed.useNixShell {
		pkgs := make([]string, 0, len(parsed.packages))
		for _, spec := range parsed.packages {
			resolved, err := cfg.resolveForLegacyNixShell(spec)
			if err != nil {
				return invocation{}, err
			}
			pkgs = append(pkgs, resolved)
		}

		// Intentionally override global NIX_PATH so nix-shell matches the pinned nixpkgs
		// instead of a host-level channel (which may point to stable or another repo).
		env := withEnv(baseEnv, "NIX_PATH", "nixpkgs="+cfg.nixpkgsPath)
		args := []string{"nix-shell"}
		if parsed.hasDashDash {
			quoted := make([]string, len(parsed.command))
			for i, arg := range parsed.command {
				quoted[i] = shellQuote(arg)
			}
			args = append(args, "--packages")
			args = append(args, pkgs...)
			args = append(args, "--run", strings.Join(quoted, " "))
		} else {
			// NOTE: Specifying another shell such as zsh in impure mode prefers rc-defined
			// environments, which can surprise users expecting a different version of the same tool.
			args = append(args, "--command", pickShell(lookPath), "--packages")
			args = append(args, pkgs...)
		}
		return invocation{binary: "nix-shell", args: args, env: env}, nil
	}

	installables := make([]string, 0, len(parsed.packages))
	needsOverrideNixpkgs := false
	for _, spec := range parsed.packages {
		installable, overrideNixpkgs, err := cfg.resolveForNixShell(spec)
		if err != nil {
			return invocation{}, err
		}
		if overrideNixpkgs {
			needsOverrideNixpkgs = true
		}
		installables = append(installables, installable)
	}

	args := []string{"nix", "shell"}
	if needsOverrideNixpkgs {
		args = append(args, "--override-input", "nixpkgs", "path:"+cfg.nixpkgsPath)
	}
	args = append(args, installables...)
	if parsed.hasDashDash {
		args = append(args, "--command")
		args = append(args, parsed.command...)
	} else {
		args = append(args, "--command", pickShell(lookPath))
	}
	return invocation{binary: "nix", args: args, env: slices.Clone(baseEnv)}, nil
}

func main() {
	parsed, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if parsed.showHelp {
		printHelp(os.Stdout)
		return
	}

	cfg, err := loadConfig(os.Getenv, os.UserHomeDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	inv, err := buildInvocation(cfg, parsed, os.Environ(), exec.LookPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	binaryPath, err := exec.LookPath(inv.binary)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to find %s in PATH: %v\n", inv.binary, err)
		os.Exit(1)
	}

	if err := syscall.Exec(binaryPath, inv.args, inv.env); err != nil {
		fmt.Fprintf(os.Stderr, "failed to exec %s: %v\n", binaryPath, err)
		os.Exit(1)
	}
}

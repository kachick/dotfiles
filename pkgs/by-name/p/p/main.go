package main

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
)

// Values injected via -ldflags -X by pkgs/by-name/p/p/package.nix.
var (
	nixpkgsPath       string
	repoSrcPath       string
	localPackagesCSV  string
	pinnedPackagesCSV string
)

type config struct {
	nixpkgsPath string
	repoSrcPath string
	localPkgs   map[string]struct{}
	pinnedPkgs  map[string]struct{}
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

func loadConfig() config {
	return config{
		nixpkgsPath: nixpkgsPath,
		repoSrcPath: repoSrcPath,
		localPkgs:   parseCSVSet(localPackagesCSV),
		pinnedPkgs:  parseCSVSet(pinnedPackagesCSV),
	}
}

func parseCSVSet(csv string) map[string]struct{} {
	set := make(map[string]struct{})
	for item := range strings.SplitSeq(csv, ",") {
		name := strings.TrimSpace(item)
		if name != "" {
			set[name] = struct{}{}
		}
	}
	return set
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
	fmt.Fprintln(w, "Run a shell or command with packages from this dotfiles repository and nixpkgs.")
	fmt.Fprintln(w, "When a package name exists in both, the dotfiles package takes priority.")
	fmt.Fprintln(w, "Use nixpkgs.<name>, local.<name>, or pinned.<name> to pick a source explicitly.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Options:")
	fmt.Fprintln(w, "  --nix-shell  Use nix-shell --packages instead of nix shell (for dev libraries and shellHook)")
	fmt.Fprintln(w, "  --help, -h   Show this help message")
}

func (c config) resolveForNixShell(spec string) (installable string, fromRepo bool, err error) {
	if name, ok := strings.CutPrefix(spec, "nixpkgs."); ok {
		if name == "" {
			return "", false, fmt.Errorf("empty package name after nixpkgs.: %s", spec)
		}
		return fmt.Sprintf("path:%s#%s", c.nixpkgsPath, name), false, nil
	}
	if name, ok := strings.CutPrefix(spec, "local."); ok {
		if name == "" {
			return "", false, fmt.Errorf("empty package name after local.: %s", spec)
		}
		if _, exists := c.localPkgs[name]; !exists {
			return "", false, fmt.Errorf("unknown local package: %s", name)
		}
		return fmt.Sprintf("path:%s#%s", c.repoSrcPath, name), true, nil
	}
	if name, ok := strings.CutPrefix(spec, "pinned."); ok {
		if name == "" {
			return "", false, fmt.Errorf("empty package name after pinned.: %s", spec)
		}
		if _, exists := c.pinnedPkgs[name]; !exists {
			return "", false, fmt.Errorf("unknown pinned package: %s", name)
		}
		return fmt.Sprintf("path:%s#%s", c.repoSrcPath, name), true, nil
	}

	if _, exists := c.localPkgs[spec]; exists {
		return fmt.Sprintf("path:%s#%s", c.repoSrcPath, spec), true, nil
	}
	if _, exists := c.pinnedPkgs[spec]; exists {
		return fmt.Sprintf("path:%s#%s", c.repoSrcPath, spec), true, nil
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
	if strings.HasPrefix(spec, "local.") || strings.HasPrefix(spec, "pinned.") {
		return "", fmt.Errorf("package %q is from dotfiles and is not supported with --nix-shell; run without --nix-shell", spec)
	}
	if _, exists := c.localPkgs[spec]; exists {
		return "", fmt.Errorf("package %q is from dotfiles (local) and is not supported with --nix-shell; run without --nix-shell", spec)
	}
	if _, exists := c.pinnedPkgs[spec]; exists {
		return "", fmt.Errorf("package %q is from dotfiles (pinned) and is not supported with --nix-shell; run without --nix-shell", spec)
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
		return invocation{}, fmt.Errorf("nixpkgs path is not configured")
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

		// Intentionally override global NIX_PATH so nix-shell matches the flake's nixpkgs input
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
	usesRepo := false
	for _, spec := range parsed.packages {
		installable, fromRepo, err := cfg.resolveForNixShell(spec)
		if err != nil {
			return invocation{}, err
		}
		if fromRepo {
			if cfg.repoSrcPath == "" {
				return invocation{}, fmt.Errorf("dotfiles repository source path is not configured")
			}
			usesRepo = true
		}
		installables = append(installables, installable)
	}

	args := []string{"nix", "shell"}
	if usesRepo {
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

	inv, err := buildInvocation(loadConfig(), parsed, os.Environ(), exec.LookPath)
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

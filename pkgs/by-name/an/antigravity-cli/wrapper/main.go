package main

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// Overridden at Nix build time with -ldflags so the wrapper stays a single
// binary next to .agy-wrapped without needing makeWrapper.
var gitBin = "git"

func shouldSkipInject(args []string) bool {
	expectValue := false
	seenPositional := false

	for _, arg := range args {
		if expectValue {
			expectValue = false
			continue
		}

		if arg == "--settings" || strings.HasPrefix(arg, "--settings=") ||
			arg == "-h" || arg == "--help" || arg == "-v" || arg == "--version" {
			return true
		}

		switch arg {
		case "--add-dir", "--agent", "--conversation", "--effort", "--input-format",
			"--json-schema", "--log-file", "--mode", "--model", "--output-format",
			"--print-timeout", "--project", "--prompt", "-p", "--prompt-interactive", "-i":
			expectValue = true
			continue
		case "--":
			return false
		}

		if strings.HasPrefix(arg, "-") {
			continue
		}

		if !seenPositional {
			seenPositional = true
			switch arg {
			case "acp", "agent", "agents", "changelog", "help", "install", "mcp",
				"mic-serve", "models", "plugin", "plugins", "remote-control", "update":
				return true
			}
		}
	}

	return false
}

func mergeSettingsJSON(data []byte, rule string) (string, error) {
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return "", err
	}

	perms := map[string]any{}
	if rawPerms, ok := root["permissions"]; ok && rawPerms != nil {
		m, ok := rawPerms.(map[string]any)
		if !ok {
			return "", fmt.Errorf("permissions field is not an object")
		}
		perms = m
	}

	var allow []any
	if rawAllow, ok := perms["allow"]; ok && rawAllow != nil {
		list, ok := rawAllow.([]any)
		if !ok {
			return "", fmt.Errorf("permissions.allow field is not an array")
		}
		allow = list
	}

	hasRule := false
	seenStrings := make(map[string]bool, len(allow)+1)
	deduped := make([]any, 0, len(allow)+1)
	for _, item := range allow {
		if s, ok := item.(string); ok {
			if seenStrings[s] {
				continue
			}
			seenStrings[s] = true
			if s == rule {
				hasRule = true
			}
		}
		deduped = append(deduped, item)
	}
	if !hasRule {
		deduped = append(deduped, rule)
	}
	perms["allow"] = deduped

	out, err := json.Marshal(map[string]any{"permissions": perms})
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func gitOutput(args ...string) (string, error) {
	out, err := exec.Command(gitBin, args...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Inject read-only sandbox access for the shared .git directory in linked
// worktrees so read-only git commands keep working inside the sandbox.
func buildInjectedArgs(args []string, home string) []string {
	if shouldSkipInject(args) {
		return args
	}

	inside, err := gitOutput("rev-parse", "--is-inside-work-tree")
	if err != nil || inside != "true" {
		return args
	}

	gitDir, err := gitOutput("rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil || gitDir == "" {
		return args
	}
	commonDir, err := gitOutput("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || commonDir == "" || gitDir == commonDir || !filepath.IsAbs(commonDir) {
		return args
	}
	info, err := os.Stat(commonDir)
	if err != nil || !info.IsDir() {
		return args
	}

	settingsFile := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	data, err := os.ReadFile(settingsFile)
	if err != nil {
		return args
	}

	rule := fmt.Sprintf("read_file(%s)", commonDir)
	merged, err := mergeSettingsJSON(data, rule)
	if err != nil {
		return args
	}

	return slices.Concat([]string{"--settings", merged}, args)
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "agy wrapper: %v\n", err)
		os.Exit(1)
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err == nil {
		exe = resolved
	}
	agyBin := filepath.Join(filepath.Dir(exe), ".agy-wrapped")

	home, _ := os.UserHomeDir()
	finalArgs := buildInjectedArgs(os.Args[1:], home)
	argv := slices.Concat([]string{agyBin}, finalArgs)
	if err := syscall.Exec(agyBin, argv, os.Environ()); err != nil {
		fmt.Fprintf(os.Stderr, "agy wrapper: exec %s: %v\n", agyBin, err)
		os.Exit(1)
	}
}

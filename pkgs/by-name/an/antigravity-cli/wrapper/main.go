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

// validateWorktreeCommonDir verifies that gitDir and commonDir form a genuine
// linked worktree pair pointing back to topLevel's .git file. Without this
// check, an untrusted repository could craft a .git/commondir file pointing at
// an arbitrary host directory (such as ~/.ssh) and get read_file permission.
func validateWorktreeCommonDir(gitDir, commonDir, topLevel string) (string, bool) {
	if gitDir == "" || commonDir == "" || topLevel == "" || gitDir == commonDir {
		return "", false
	}
	if !filepath.IsAbs(gitDir) || !filepath.IsAbs(commonDir) || !filepath.IsAbs(topLevel) {
		return "", false
	}

	resolvedCommon, err := filepath.EvalSymlinks(commonDir)
	if err != nil {
		return "", false
	}
	if strings.ContainsAny(resolvedCommon, ")\r\n\x00") {
		return "", false
	}

	// Verify commonDir looks like a real git directory (HEAD file and objects dir).
	headInfo, err := os.Stat(filepath.Join(resolvedCommon, "HEAD"))
	if err != nil || headInfo.IsDir() {
		return "", false
	}
	objectsInfo, err := os.Stat(filepath.Join(resolvedCommon, "objects"))
	if err != nil || !objectsInfo.IsDir() {
		return "", false
	}

	resolvedGitDir, err := filepath.EvalSymlinks(gitDir)
	if err != nil {
		return "", false
	}
	worktreesDir := filepath.Join(resolvedCommon, "worktrees")
	if filepath.Dir(resolvedGitDir) != worktreesDir {
		return "", false
	}

	// Require bidirectional confirmation: commonDir/worktrees/<name>/gitdir must
	// resolve back to topLevel/.git so an untrusted repo cannot point at another
	// repository's .git directory or an arbitrary host path.
	backRefBytes, err := os.ReadFile(filepath.Join(resolvedGitDir, "gitdir"))
	if err != nil {
		return "", false
	}
	backRef := strings.TrimSpace(string(backRefBytes))
	if backRef == "" {
		return "", false
	}
	if !filepath.IsAbs(backRef) {
		backRef = filepath.Join(resolvedGitDir, backRef)
	}
	resolvedBackRef, err := filepath.EvalSymlinks(backRef)
	if err != nil {
		return "", false
	}
	resolvedDotGit, err := filepath.EvalSymlinks(filepath.Join(topLevel, ".git"))
	if err != nil {
		return "", false
	}
	if resolvedBackRef != resolvedDotGit {
		return "", false
	}

	return resolvedCommon, true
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

	topLevel, err := gitOutput("rev-parse", "--path-format=absolute", "--show-toplevel")
	if err != nil || topLevel == "" {
		return args
	}
	gitDir, err := gitOutput("rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil || gitDir == "" {
		return args
	}
	commonDir, err := gitOutput("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return args
	}
	verifiedCommonDir, ok := validateWorktreeCommonDir(gitDir, commonDir, topLevel)
	if !ok {
		return args
	}

	settingsFile := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	data, err := os.ReadFile(settingsFile)
	if err != nil {
		return args
	}

	rule := fmt.Sprintf("read_file(%s)", verifiedCommonDir)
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

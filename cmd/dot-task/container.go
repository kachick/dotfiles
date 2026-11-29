package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultLocalContainerImage = "localhost/home:latest"

func runContainerBuild(args []string, e env) error {
	force := false
	for _, arg := range args {
		switch arg {
		case "--force":
			force = true
		default:
			return fmt.Errorf("unknown option %q (usage: dot-task container-build [--force])", arg)
		}
	}

	out, err := e.cmdOutput("nix", "build", ".#container-layered.passthru.stream", "--no-link", "--print-out-paths")
	if err != nil {
		return fmt.Errorf("building container stream script: %w", err)
	}
	streamPath := strings.TrimSpace(string(out))
	if streamPath == "" {
		return fmt.Errorf("nix build returned empty stream path")
	}

	cacheBase, err := e.cacheDir()
	if err != nil {
		cacheBase = filepath.Join(os.TempDir(), ".cache")
	}
	cacheFile := filepath.Join(cacheBase, "dotfiles", "container-build-state")

	// Skip streaming the full tar archive into podman when the exact Nix stream
	// output is already loaded as localhost/home:latest.
	if !force {
		exists, err := e.cmdExitOK("podman", "image", "exists", defaultLocalContainerImage)
		if err != nil {
			return fmt.Errorf("checking local container image: %w", err)
		}
		if exists {
			if cachedBytes, readErr := os.ReadFile(cacheFile); readErr == nil {
				currentIDBytes, inspectErr := e.cmdOutput("podman", "image", "inspect", "--format", "{{.Id}}", defaultLocalContainerImage)
				if inspectErr == nil {
					currentID := strings.TrimSpace(string(currentIDBytes))
					cachedState := strings.TrimSpace(string(cachedBytes))
					if cachedState == streamPath+" "+currentID {
						if e.stdout != nil {
							fmt.Fprintf(e.stdout, "Local image '%s' is already up to date; skipping podman load.\n", defaultLocalContainerImage)
						}
						return nil
					}
				}
			}
		}
	}

	if err := e.runPipe(streamPath, nil, "podman", []string{"load"}); err != nil {
		return fmt.Errorf("streaming container image into podman: %w", err)
	}

	loadedIDBytes, err := e.cmdOutput("podman", "image", "inspect", "--format", "{{.Id}}", defaultLocalContainerImage)
	if err != nil {
		return fmt.Errorf("inspecting loaded container image: %w", err)
	}
	loadedID := strings.TrimSpace(string(loadedIDBytes))

	if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err != nil {
		return fmt.Errorf("creating container cache directory: %w", err)
	}
	if err := os.WriteFile(cacheFile, []byte(fmt.Sprintf("%s %s\n", streamPath, loadedID)), 0o644); err != nil {
		return fmt.Errorf("writing container build state: %w", err)
	}
	return nil
}

type containerTestOptions struct {
	mode     string
	image    string
	showHelp bool
}

func parseContainerTestArgs(args []string) (containerTestOptions, error) {
	opts := containerTestOptions{
		mode:  "local",
		image: defaultLocalContainerImage,
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--ghcr":
			if i+1 >= len(args) || args[i+1] == "" {
				return containerTestOptions{}, fmt.Errorf("--ghcr requires a tag argument")
			}
			opts.mode = "ghcr"
			opts.image = "ghcr.io/kachick/home:" + args[i+1]
			i++
		case "--image":
			if i+1 >= len(args) || args[i+1] == "" {
				return containerTestOptions{}, fmt.Errorf("--image requires an image argument")
			}
			opts.mode = "image"
			opts.image = args[i+1]
			i++
		case "--local":
			opts.mode = "local"
			if i+1 < len(args) && args[i+1] != "" && !strings.HasPrefix(args[i+1], "--") {
				opts.image = args[i+1]
				i++
			} else {
				opts.image = defaultLocalContainerImage
			}
		case "-h", "--help":
			opts.showHelp = true
			return opts, nil
		default:
			if strings.HasPrefix(arg, "localhost/") {
				opts.mode = "local"
			} else {
				opts.mode = "image"
			}
			opts.image = arg
		}
	}
	return opts, nil
}

func runContainerTest(args []string, e env) error {
	opts, err := parseContainerTestArgs(args)
	if err != nil {
		return err
	}
	if opts.showHelp {
		if e.stdout != nil {
			fmt.Fprint(e.stdout, `Usage: dot-task container-test [OPTIONS] [IMAGE]

Options:
  --local [IMAGE]     Test a local image (default: localhost/home:latest)
  --ghcr <TAG>        Test ghcr.io/kachick/home:<TAG>
  --image <IMAGE>     Test a specific image directly
  -h, --help          Show this help message
`)
		}
		return nil
	}

	runArgs := []string{"run", "--detach", "--rm"}
	if opts.mode == "local" {
		exists, err := e.cmdExitOK("podman", "image", "exists", opts.image)
		if err != nil {
			return fmt.Errorf("checking local image %s: %w", opts.image, err)
		}
		if !exists {
			return fmt.Errorf("local image '%s' not found; run 'task container:build' first", opts.image)
		}
		runArgs = append(runArgs, "--pull=never")
	}
	runArgs = append(runArgs, opts.image)

	out := func(format string, a ...any) {
		if e.stdout != nil {
			fmt.Fprintf(e.stdout, format, a...)
		}
	}

	out("==> Testing container image: %s\n", opts.image)

	idBytes, err := e.cmdOutput("podman", runArgs...)
	if err != nil {
		return fmt.Errorf("starting test container: %w", err)
	}
	containerID := strings.TrimSpace(string(idBytes))
	if containerID == "" {
		return fmt.Errorf("podman run returned empty container ID")
	}
	defer func() {
		_, _ = e.cmdCombinedOutput("podman", "kill", containerID)
	}()

	if e.sleep != nil {
		e.sleep(time.Second)
	}

	out("==> [1/5] Checking subprocess PATH resolution for Nix profile tools\n")
	if _, err := e.cmdCombinedOutput("podman", "exec", "--user=visitor", containerID, "which", "fd"); err != nil {
		return fmt.Errorf("direct PATH check for 'fd' failed: %w", err)
	}
	if _, err := e.cmdCombinedOutput("podman", "exec", "--user=visitor", containerID, "sh", "-c", "which fd"); err != nil {
		return fmt.Errorf("subshell PATH check for 'fd' failed: %w", err)
	}
	out("    PASS: 'fd' is found in PATH in direct and subshell invocations\n")

	out("==> [2/5] Checking login shell startup for setlocale warnings\n")
	shellOutput, err := e.cmdCombinedOutputWithStdin(
		"exit\n",
		"podman", "exec", "--user=visitor", "--workdir=/home/visitor", "--env=TERM=xterm", "--interactive",
		containerID, "/home/visitor/.nix-profile/bin/bash", "--login", "-i",
	)
	if err != nil {
		return fmt.Errorf("login shell startup check failed: %w\n%s", err, string(shellOutput))
	}
	if strings.Contains(strings.ToLower(string(shellOutput)), "cannot change locale") {
		return fmt.Errorf("setlocale warning detected in login shell startup:\n%s", string(shellOutput))
	}
	out("    PASS: No setlocale warnings in login shell startup\n")

	out("==> [3/5] Checking locale environment values\n")
	localeOutput, err := e.cmdOutput(
		"podman", "exec", "--user=visitor", "--workdir=/home/visitor",
		containerID, "/home/visitor/.nix-profile/bin/bash", "--login", "-c", "locale",
	)
	if err != nil {
		return fmt.Errorf("locale check failed: %w", err)
	}
	if !strings.Contains(string(localeOutput), "LANG=ja_JP.UTF-8") {
		return fmt.Errorf("expected LANG=ja_JP.UTF-8, got:\n%s", string(localeOutput))
	}
	out("    PASS: LANG=ja_JP.UTF-8 is correctly set\n")

	out("==> [4/5] Checking Nix daemon and store access as non-root user\n")
	nixInfo, err := e.cmdCombinedOutput(
		"podman", "exec", "--user=visitor", "--workdir=/home/visitor",
		containerID, "nix", "store", "info", "--store", "daemon",
	)
	if err != nil {
		return fmt.Errorf("nix store info check failed: %w\n%s", err, string(nixInfo))
	}
	if !strings.Contains(string(nixInfo), "Trusted: 1") {
		return fmt.Errorf("expected trusted nix-daemon connection, got:\n%s", string(nixInfo))
	}
	out("    PASS: nix-daemon is active and trusts visitor\n")

	out("==> [5/5] Checking container-sandbox missing-local-image error handling\n")
	repoRoot, err := e.getwd()
	if err != nil {
		return fmt.Errorf("getting repository root: %w", err)
	}
	sandboxBin := filepath.Join(repoRoot, "dist", "container-sandbox")
	var missingOut []byte
	var missingErr error
	if isExecutableFile(sandboxBin) {
		missingOut, missingErr = e.cmdCombinedOutput(sandboxBin, "--local", "localhost/nonexistent-dotfiles-test:latest")
	} else {
		missingOut, missingErr = e.cmdCombinedOutput("nix", "run", repoRoot+"#container-sandbox", "--", "--local", "localhost/nonexistent-dotfiles-test:latest")
	}
	if missingErr == nil {
		return fmt.Errorf("expected container-sandbox to fail for a missing local image")
	}
	missingText := string(missingOut)
	if !strings.Contains(missingText, "task container:build") {
		return fmt.Errorf("expected missing-image guidance, got:\n%s", missingText)
	}
	if strings.Contains(missingText, "name or ID cannot be empty") {
		return fmt.Errorf("unexpected empty container ID error:\n%s", missingText)
	}
	out("    PASS: container-sandbox fails cleanly when a local image is missing\n")

	out("==> All container smoke tests passed!\n")
	return nil
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return (info.Mode() & 0o111) != 0
}

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultLocalImage = "localhost/home:latest"
	ghcrImagePrefix   = "ghcr.io/kachick/home:"
)

type imageMode int

const (
	modeLocal imageMode = iota
	modeGHCR
	modeImage
)

type options struct {
	mode     imageMode
	image    string
	live     bool
	allowNet bool
	showHelp bool
	cmd      []string
}

type exitError struct {
	code int
}

func (e *exitError) Error() string {
	return fmt.Sprintf("exit status %d", e.code)
}

type runner struct {
	stdin      io.Reader
	stdout     io.Writer
	stderr     io.Writer
	isTTY      func() bool
	getenv     func(string) string
	getwd      func() (string, error)
	sleep      func(time.Duration)
	runCapture func(name string, args ...string) (string, error)
	runQuiet   func(name string, args ...string) error
	runAttach  func(name string, args ...string) error
}

func defaultRunner() *runner {
	return &runner{
		stdin:  os.Stdin,
		stdout: os.Stdout,
		stderr: os.Stderr,
		isTTY: func() bool {
			return isTerminal(os.Stdin) && isTerminal(os.Stdout)
		},
		getenv: os.Getenv,
		getwd:  os.Getwd,
		sleep:  time.Sleep,
		runCapture: func(name string, args ...string) (string, error) {
			cmd := exec.Command(name, args...)
			var out bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = os.Stderr
			err := cmd.Run()
			return strings.TrimSpace(out.String()), err
		},
		runQuiet: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdout = io.Discard
			cmd.Stderr = io.Discard
			return cmd.Run()
		},
		runAttach: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			return cmd.Run()
		},
	}
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func printHelp(w io.Writer) {
	_, _ = io.WriteString(w, `Usage: container-sandbox [OPTIONS] [-- COMMAND...]

Options:
  --local [IMAGE]     Run a local image (default: localhost/home:latest)
  --ghcr <TAG>        Pull and run ghcr.io/kachick/home:<TAG>
  --image <IMAGE>     Run a specific image directly
  --live              Mount the current dotfiles repo read-only at /workspace/dotfiles
  --allow-net         Enable container networking (default: --network=none)
  -h, --help          Show this help message
`)
}

func parseArgs(args []string) (options, error) {
	opts := options{
		mode: modeLocal,
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--ghcr":
			if i+1 >= len(args) || args[i+1] == "" {
				return opts, errors.New("Error: --ghcr requires a tag argument")
			}
			opts.mode = modeGHCR
			opts.image = args[i+1]
			i++
		case "--image":
			if i+1 >= len(args) || args[i+1] == "" {
				return opts, errors.New("Error: --image requires an image argument")
			}
			opts.mode = modeImage
			opts.image = args[i+1]
			i++
		case "--local":
			opts.mode = modeLocal
			if i+1 < len(args) && args[i+1] != "" && !strings.HasPrefix(args[i+1], "-") {
				opts.image = args[i+1]
				i++
			} else {
				opts.image = ""
			}
		case "--live":
			opts.live = true
		case "--allow-net":
			opts.allowNet = true
		case "-h", "--help":
			opts.showHelp = true
			return opts, nil
		case "--":
			opts.cmd = append([]string(nil), args[i+1:]...)
			return opts, nil
		default:
			return opts, fmt.Errorf("Error: Unknown option '%s'", arg)
		}
	}

	return opts, nil
}

func isSecretFilename(name string) bool {
	lower := strings.ToLower(name)
	if lower == ".env" || strings.HasPrefix(lower, ".env.") {
		switch lower {
		case ".env.example", ".env.sample", ".env.template", ".env.dist":
			return false
		default:
			return true
		}
	}
	switch lower {
	case ".netrc", ".npmrc", ".pypirc", "age-key.txt", "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa":
		return true
	}
	if strings.HasSuffix(lower, ".age-key") {
		return true
	}
	switch filepath.Ext(lower) {
	case ".pem", ".key", ".p12", ".pfx", ".kdbx":
		return true
	}
	return false
}

// Walk the mounted repo tree so nested .env* and key files are masked, not only top-level .env.
func findSecretFiles(root string) ([]string, error) {
	var secrets []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if !isSecretFilename(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if strings.Contains(relSlash, ":") {
			return fmt.Errorf("secret path contains ':' and cannot be masked safely: %s", relSlash)
		}
		secrets = append(secrets, relSlash)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(secrets)
	return secrets, nil
}

func (r *runner) resolveRepoRoot() (string, error) {
	if out, err := r.runCapture("git", "rev-parse", "--show-toplevel"); err == nil && out != "" {
		return out, nil
	}
	return r.getwd()
}

func (r *runner) run(args []string) error {
	opts, err := parseArgs(args)
	if err != nil {
		fmt.Fprintln(r.stderr, err)
		if strings.HasPrefix(err.Error(), "Error: Unknown option") {
			printHelp(r.stderr)
		}
		return &exitError{code: 1}
	}
	if opts.showHelp {
		printHelp(r.stdout)
		return nil
	}

	var targetImage string
	switch opts.mode {
	case modeGHCR:
		_, _ = io.WriteString(r.stdout, `============
if you encounter errors with ghcr.io images, may need following setup

# https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry
export CR_PAT=YOUR_GHCR_TOKEN
echo $CR_PAT | podman login ghcr.io -u YOUR_USERNAME --password-stdin
============
`)
		pulled, pullErr := r.runCapture("podman", "pull", ghcrImagePrefix+opts.image)
		if pullErr != nil {
			return wrapExitError(pullErr)
		}
		targetImage = pulled
	case modeImage:
		targetImage = opts.image
	default:
		if opts.image != "" {
			targetImage = opts.image
		} else {
			targetImage = defaultLocalImage
		}
	}

	// Tier A containment: disable container networking by default so guest code cannot
	// reach host services, LAN, or Tailscale unless --allow-net is passed explicitly.
	runArgs := []string{"run", "--detach", "--rm"}
	if !opts.allowNet {
		runArgs = append(runArgs, "--network=none")
	}
	if opts.mode == modeLocal {
		if err := r.runQuiet("podman", "image", "exists", targetImage); err != nil {
			fmt.Fprintf(r.stderr, "Error: Local image '%s' not found. Run 'task container:build' first.\n", targetImage)
			return &exitError{code: 1}
		}
		runArgs = append(runArgs, "--pull=never")
	}

	if opts.live {
		repoRoot, err := r.resolveRepoRoot()
		if err != nil {
			return fmt.Errorf("resolve dotfiles repo root: %w", err)
		}
		secretFiles, err := findSecretFiles(repoRoot)
		if err != nil {
			return fmt.Errorf("scan secret files in %s: %w", repoRoot, err)
		}
		runArgs = append(runArgs, "--volume", repoRoot+":/workspace/dotfiles:ro")
		for _, rel := range secretFiles {
			runArgs = append(runArgs, "--volume", "/dev/null:/workspace/dotfiles/"+rel+":ro")
		}
		fmt.Fprintf(r.stdout, `Live mount enabled: %s -> /workspace/dotfiles (read-only)
Apply changes inside the container with:
  nix run /workspace/dotfiles#home-manager -- switch --flake /workspace/dotfiles#visitor@container
`, repoRoot)
	}

	runArgs = append(runArgs, targetImage)
	containerID, err := r.runCapture("podman", runArgs...)
	if err != nil {
		return wrapExitError(err)
	}
	if containerID == "" {
		return errors.New("podman run returned an empty container ID")
	}

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			_ = r.runQuiet("podman", "kill", containerID)
		})
	}
	defer cleanup()

	// Forward SIGINT to the interactive container shell instead of terminating early,
	// while cleaning up the container on SIGTERM.
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case sig := <-sigCh:
				if sig == syscall.SIGTERM {
					cleanup()
				}
			case <-done:
				return
			}
		}
	}()

	// Wait for systemd inside the container to be ready.
	r.sleep(time.Second)

	term := r.getenv("TERM")
	if term == "" {
		term = "xterm"
	}

	execArgs := []string{
		"exec",
		"--user=visitor",
		"--workdir=/home/visitor",
		"--env=TERM=" + term,
		"--interactive",
	}
	if r.isTTY() {
		execArgs = append(execArgs, "--tty")
	}
	execArgs = append(execArgs, containerID)

	if len(opts.cmd) == 0 {
		execArgs = append(execArgs, "/home/visitor/.nix-profile/bin/bash", "--login")
	} else {
		execArgs = append(execArgs, opts.cmd...)
	}

	if err := r.runAttach("podman", execArgs...); err != nil {
		return wrapExitError(err)
	}
	return nil
}

func wrapExitError(err error) error {
	if execErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return &exitError{code: execErr.ExitCode()}
	}
	return err
}

func main() {
	r := defaultRunner()
	if err := r.run(os.Args[1:]); err != nil {
		if exitErr, ok := errors.AsType[*exitError](err); ok {
			os.Exit(exitErr.code)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

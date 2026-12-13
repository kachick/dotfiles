package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/kachick/dotfiles/internal/runner"
)

type env struct {
	stdin                      io.Reader
	stdout                     io.Writer
	stderr                     io.Writer
	runCmd                     func(name string, args ...string) error
	runCmdInDir                func(dir, name string, args ...string) error
	runPipe                    func(srcName string, srcArgs []string, dstName string, dstArgs []string) error
	runParallel                func(cmds runner.Commands, opts runner.ParallelOptions) error
	cmdOutput                  func(name string, args ...string) ([]byte, error)
	cmdCombinedOutput          func(name string, args ...string) ([]byte, error)
	cmdCombinedOutputWithStdin func(stdin, name string, args ...string) ([]byte, error)
	cmdExitOK                  func(name string, args ...string) (bool, error)
	selectItem                 func(items []string, prompt, header string) (string, error)
	selectItemWithOptions      func(items []string, opts fzfOptions) (string, error)
	isTerminal                 func() bool
	fileExists                 func(path string) bool
	getwd                      func() (string, error)
	hostname                   func() (string, error)
	getenv                     func(key string) string
	now                        func() time.Time
	sleep                      func(time.Duration)
	cacheDir                   func() (string, error)
	executable                 func() (string, error)
	httpClient                 *http.Client
}

func isCharDevice(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func defaultEnv() env {
	return env{
		stdin:  os.Stdin,
		stdout: os.Stdout,
		stderr: os.Stderr,
		runCmd: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			return cmd.Run()
		},
		runCmdInDir: func(dir, name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Dir = dir
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			return cmd.Run()
		},
		runPipe: func(srcName string, srcArgs []string, dstName string, dstArgs []string) error {
			src := exec.Command(srcName, srcArgs...)
			dst := exec.Command(dstName, dstArgs...)
			pipe, err := src.StdoutPipe()
			if err != nil {
				return err
			}
			src.Stderr = os.Stderr
			dst.Stdin = pipe
			dst.Stdout = os.Stdout
			dst.Stderr = os.Stderr

			if err := dst.Start(); err != nil {
				return err
			}
			if err := src.Start(); err != nil {
				_ = dst.Process.Kill()
				_ = dst.Wait()
				return err
			}
			srcErr := src.Wait()
			dstErr := dst.Wait()
			if srcErr != nil {
				return srcErr
			}
			return dstErr
		},
		runParallel: func(cmds runner.Commands, opts runner.ParallelOptions) error {
			return cmds.ParallelRunWithOptions(opts)
		},
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			cmd := exec.Command(name, args...)
			cmd.Stderr = os.Stderr
			return cmd.Output()
		},
		cmdCombinedOutput: func(name string, args ...string) ([]byte, error) {
			cmd := exec.Command(name, args...)
			return cmd.CombinedOutput()
		},
		cmdCombinedOutputWithStdin: func(stdin, name string, args ...string) ([]byte, error) {
			cmd := exec.Command(name, args...)
			cmd.Stdin = strings.NewReader(stdin)
			return cmd.CombinedOutput()
		},
		cmdExitOK: func(name string, args ...string) (bool, error) {
			cmd := exec.Command(name, args...)
			err := cmd.Run()
			if err == nil {
				return true, nil
			}
			if _, ok := err.(*exec.ExitError); ok {
				return false, nil
			}
			return false, err
		},
		selectItem: func(items []string, prompt, header string) (string, error) {
			return selectWithFzf(items, prompt, header, os.Stderr)
		},
		selectItemWithOptions: func(items []string, opts fzfOptions) (string, error) {
			return selectWithFzfOptions(items, opts, os.Stderr)
		},
		isTerminal: func() bool {
			return isCharDevice(os.Stdin) && isCharDevice(os.Stderr)
		},
		fileExists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		getwd:      os.Getwd,
		hostname:   os.Hostname,
		getenv:     os.Getenv,
		now:        time.Now,
		sleep:      time.Sleep,
		cacheDir:   os.UserCacheDir,
		executable: os.Executable,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

func main() {
	if err := run(os.Args[1:], defaultEnv()); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, e env) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: dot-task <apply|diff|nixos|home-manager|check-nixos|check-sample-nixos|nixos-iso|container-build|container-test|test|test-pkg|check|ci-dev|tui|update|ghcr> [args]")
	}

	subcommand := args[0]
	rest := args[1:]
	switch subcommand {
	case "apply":
		return runApply(rest, e)
	case "diff":
		return runDiff(rest, e)
	case "nixos":
		return runNixos(rest, e)
	case "home-manager":
		return runHomeManager(rest, e)
	case "check-nixos":
		return runCheckNixos(rest, e)
	case "check-sample-nixos":
		return runCheckSampleNixos(rest, e)
	case "nixos-iso":
		return runNixosISO(rest, e)
	case "container-build":
		return runContainerBuild(rest, e)
	case "container-test":
		return runContainerTest(rest, e)
	case "test":
		return runTest(rest, e)
	case "test-pkg":
		return runTestPkg(rest, e)
	case "check":
		return runCheck(rest, e)
	case "ci-dev":
		return runCIDev(rest, e)
	case "tui":
		return runTUI(rest, e)
	case "update":
		return runUpdate(rest, e)
	case "ghcr":
		return runGHCR(rest, e)
	case "ghcr-preview":
		return runGHCRPreview(rest, e)
	default:
		return fmt.Errorf("unknown subcommand %q (usage: dot-task <apply|diff|nixos|home-manager|check-nixos|check-sample-nixos|nixos-iso|test|test-pkg|check|ci-dev|tui|update|ghcr> [args])", subcommand)
	}
}

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type runner struct {
	stat      func(string) (os.FileInfo, error)
	gitStatus func(args ...string) int
}

func defaultRunner() runner {
	return runner{
		stat: os.Stat,
		gitStatus: func(args ...string) int {
			cmd := exec.Command("git", args...)
			err := cmd.Run()
			if err == nil {
				return 0
			}
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return exitErr.ExitCode()
			}
			return 128
		},
	}
}

// Work around eza --git-ignore limitations (libgit2):
// - Passing a git-ignored directory (e.g. `lat ./dist`) hides all children inside it.
// - Passing `./dir` with a leading `./` can fail to match nested ignore rules.
// - eza has no flag to unset an earlier `--git-ignore` (https://github.com/eza-community/eza/issues/1875).
// Also hide `.git` via `--ignore-glob=.git` because `la` passes `--all`.
func (r runner) isGitWorkingDirNotIgnored(dir string) bool {
	info, err := r.stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}

	if r.gitStatus("check-ignore", "--quiet", "--", dir) == 0 {
		return false
	}

	// git check-ignore exits with:
	//   0: path is ignored (including `<dir>/.gitignore` with `*`)
	//   1: path is not ignored (and inside a git work tree)
	// 128: not a git repository, or inside `.git/`
	return r.gitStatus("-C", dir, "check-ignore", "--quiet", ".") == 1
}

func takesOptionValue(arg string) bool {
	switch arg {
	case "-L", "--level", "-I", "--ignore-glob", "-s", "--sort",
		"-t", "--time", "--time-style", "--color", "--colour",
		"--icons", "--hyperlink", "-w", "--width":
		return true
	default:
		return false
	}
}

func stripLeadingDotSlash(path string) string {
	clean := path
	for strings.HasPrefix(clean, "./") {
		rest := strings.TrimPrefix(clean, "./")
		if strings.HasPrefix(rest, "-") {
			break
		}
		clean = rest
	}
	if clean == "" {
		return "."
	}
	return clean
}

func buildLaArgs(inputArgs []string, r runner) []string {
	useGitIgnore := true
	ignoreGitDir := true
	hasPathArg := false
	afterDashDash := false
	expectOptArg := false

	args := make([]string, 0, len(inputArgs))
	for _, arg := range inputArgs {
		if expectOptArg {
			expectOptArg = false
			args = append(args, arg)
			continue
		}

		if !afterDashDash {
			if arg == "--" {
				afterDashDash = true
				args = append(args, arg)
				continue
			}
			if takesOptionValue(arg) {
				expectOptArg = true
				args = append(args, arg)
				continue
			}
			if strings.HasPrefix(arg, "-") {
				args = append(args, arg)
				continue
			}
		}

		hasPathArg = true
		if _, err := r.stat(arg); err == nil {
			if !r.isGitWorkingDirNotIgnored(arg) {
				useGitIgnore = false
			}

			cleanPath := stripLeadingDotSlash(arg)
			args = append(args, cleanPath)

			trimmed := strings.TrimSuffix(cleanPath, "/")
			if trimmed == ".git" || strings.HasSuffix(trimmed, "/.git") {
				ignoreGitDir = false
			}
		} else {
			args = append(args, arg)
		}
	}

	if !hasPathArg {
		if !r.isGitWorkingDirNotIgnored(".") {
			useGitIgnore = false
		}
	}

	opts := make([]string, 0, 3)
	if useGitIgnore {
		opts = append(opts, "--git-ignore")
	}
	if ignoreGitDir {
		opts = append(opts, "--ignore-glob=.git")
	}
	opts = append(opts, "--tree")

	return append(opts, args...)
}

func main() {
	laArgs := buildLaArgs(os.Args[1:], defaultRunner())
	cmd := exec.Command("la", laArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "lat: %v\n", err)
		os.Exit(1)
	}
}

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const (
	defaultPromptDelay       = 700 * time.Millisecond
	defaultMinTimeoutElapsed = 10 * time.Second
	defaultMaxAttempts       = 4
)

type runtimeDeps struct {
	stdin             io.Reader
	stdout            io.Writer
	stderr            io.Writer
	openPromptWriter  func() (io.Writer, func())
	sshKeygenBin      string
	promptDelay       time.Duration
	minTimeoutElapsed time.Duration
	maxAttempts       int
	now               func() time.Time
}

func defaultDeps() runtimeDeps {
	return runtimeDeps{
		stdin:             os.Stdin,
		stdout:            os.Stdout,
		stderr:            os.Stderr,
		openPromptWriter:  openTTYOrStderr,
		sshKeygenBin:      "ssh-keygen",
		promptDelay:       defaultPromptDelay,
		minTimeoutElapsed: defaultMinTimeoutElapsed,
		maxAttempts:       defaultMaxAttempts,
		now:               time.Now,
	}
}

// openTTYOrStderr writes touch prompts directly to /dev/tty because git
// buffers stderr from gpg.ssh.program until the process exits.
func openTTYOrStderr() (io.Writer, func()) {
	f, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return os.Stderr, func() {}
	}
	return f, func() { _ = f.Close() }
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], defaultDeps()))
}

func run(ctx context.Context, args []string, deps runtimeDeps) int {
	if !isSignOperation(args) {
		return passthrough(ctx, args, deps)
	}

	var stdinData []byte
	readStdin := readsFromStdin(args)
	if readStdin {
		var err error
		stdinData, err = io.ReadAll(deps.stdin)
		if err != nil {
			fmt.Fprintf(deps.stderr, "git-ssh-sign: read stdin: %v\n", err)
			return 1
		}
	}

	promptW, closePrompt := deps.openPromptWriter()
	defer closePrompt()

	maxAttempts := max(deps.maxAttempts, 1)

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 {
			fmt.Fprintf(
				promptW,
				"YubiKey touch timed out; retrying (%d/%d). Touch YubiKey now...\n",
				attempt,
				maxAttempts,
			)
		}

		var stdoutBuf, stderrBuf bytes.Buffer
		cmd := exec.CommandContext(ctx, deps.sshKeygenBin, args...)
		if readStdin {
			cmd.Stdin = bytes.NewReader(stdinData)
		}
		cmd.Stdout = &stdoutBuf
		cmd.Stderr = &stderrBuf

		var stopPrompt func()
		if attempt == 1 && deps.promptDelay >= 0 {
			stopPrompt = startDelayedPrompt(deps.promptDelay, func() {
				fmt.Fprintf(promptW, "Waiting for YubiKey touch (attempt 1/%d)...\n", maxAttempts)
			})
		}

		start := deps.now()
		err := cmd.Run()
		elapsed := deps.now().Sub(start)

		if stopPrompt != nil {
			stopPrompt()
		}

		if err == nil {
			_, _ = deps.stdout.Write(stdoutBuf.Bytes())
			_, _ = deps.stderr.Write(stderrBuf.Bytes())
			return 0
		}

		stderrText := stderrBuf.String()
		if ctx.Err() == nil &&
			attempt < maxAttempts &&
			elapsed >= deps.minTimeoutElapsed &&
			isAgentRefused(stderrText) {
			continue
		}

		_, _ = deps.stdout.Write(stdoutBuf.Bytes())
		_, _ = deps.stderr.Write(stderrBuf.Bytes())
		if ctx.Err() == nil && isAgentRefused(stderrText) && elapsed < deps.minTimeoutElapsed {
			fmt.Fprintf(deps.stderr, "Hint: run unlock-ssh-keys if the YubiKey signing key is not loaded.\n")
		}
		return exitCode(err)
	}

	return 1
}

func startDelayedPrompt(delay time.Duration, fn func()) func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			fn()
		case <-stop:
		}
	}()
	return func() {
		close(stop)
		<-done
	}
}

func passthrough(ctx context.Context, args []string, deps runtimeDeps) int {
	cmd := exec.CommandContext(ctx, deps.sshKeygenBin, args...)
	cmd.Stdin = deps.stdin
	cmd.Stdout = deps.stdout
	cmd.Stderr = deps.stderr
	if err := cmd.Run(); err != nil {
		return exitCode(err)
	}
	return 0
}

func exitCode(err error) int {
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		if code := exitErr.ExitCode(); code >= 0 {
			return code
		}
	}
	return 1
}

func isAgentRefused(stderr string) bool {
	return strings.Contains(stderr, "agent refused operation")
}

func isSignOperation(args []string) bool {
	for i := range args {
		arg := args[i]
		if arg == "--" {
			return false
		}
		if arg == "-Y" {
			return i+1 < len(args) && args[i+1] == "sign"
		}
		if strings.HasPrefix(arg, "-Y") {
			return arg == "-Ysign"
		}
	}
	return false
}

// readsFromStdin reports whether `ssh-keygen -Y sign` will read data from stdin
// (no positional file arguments, or "-" passed as a file argument).
func readsFromStdin(args []string) bool {
	hasFileArg := false
	afterDoubleDash := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !afterDoubleDash {
			if arg == "--" {
				afterDoubleDash = true
				continue
			}
			if strings.HasPrefix(arg, "-") && len(arg) > 1 {
				// Options that take a separate argument in `ssh-keygen -Y sign`.
				switch arg {
				case "-Y", "-n", "-f", "-O", "-P", "-D", "-I", "-V", "-s", "-z":
					i++
				}
				continue
			}
		}
		if arg == "-" {
			return true
		}
		hasFileArg = true
	}

	return !hasFileArg
}

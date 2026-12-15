package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	envFakeMode    = "GIT_SSH_SIGN_TEST_FAKE_MODE"
	envFakeCounter = "GIT_SSH_SIGN_TEST_COUNTER_FILE"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(envFakeMode); mode != "" {
		os.Exit(runFakeKeygen(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runFakeKeygen(mode string, args []string) int {
	counterPath := os.Getenv(envFakeCounter)
	attempt := 1
	if counterPath != "" {
		if data, err := os.ReadFile(counterPath); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				attempt = n + 1
			}
		}
		_ = os.WriteFile(counterPath, []byte(strconv.Itoa(attempt)), 0o600)
	}

	switch mode {
	case "passthrough":
		fmt.Fprintf(os.Stdout, "verify-ok:%s\n", strings.Join(args, " "))
		return 0
	case "fast-sign":
		fmt.Fprint(os.Stdout, "-----BEGIN SSH SIGNATURE-----\nfast\n-----END SSH SIGNATURE-----\n")
		return 0
	case "slow-sign":
		time.Sleep(80 * time.Millisecond)
		fmt.Fprint(os.Stdout, "-----BEGIN SSH SIGNATURE-----\nslow\n-----END SSH SIGNATURE-----\n")
		return 0
	case "timeout-then-ok-file":
		if attempt == 1 {
			time.Sleep(60 * time.Millisecond)
			fmt.Fprint(os.Stderr, "Signing file /tmp/buf\nCouldn't sign message (signer): agent refused operation?\n")
			return 255
		}
		fmt.Fprint(os.Stdout, "-----BEGIN SSH SIGNATURE-----\nretried\n-----END SSH SIGNATURE-----\n")
		return 0
	case "timeout-then-ok-stdin":
		input, _ := io.ReadAll(os.Stdin)
		if attempt == 1 {
			time.Sleep(60 * time.Millisecond)
			fmt.Fprint(os.Stderr, "Signing data on standard input\nCouldn't sign message (signer): agent refused operation\n")
			return 255
		}
		fmt.Fprintf(os.Stdout, "signed:%s", string(input))
		return 0
	case "immediate-refused":
		fmt.Fprint(os.Stderr, "Couldn't sign message (signer): agent refused operation?\n")
		return 255
	case "always-timeout":
		time.Sleep(60 * time.Millisecond)
		fmt.Fprintf(os.Stderr, "attempt %d: agent refused operation\n", attempt)
		return 255
	default:
		fmt.Fprintf(os.Stderr, "unknown fake mode: %s\n", mode)
		return 2
	}
}

func TestIsSignOperation(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{[]string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub", "/tmp/buf"}, true},
		{[]string{"-Ysign", "-n", "git", "-f", "/tmp/k.pub"}, true},
		{[]string{"-Y", "verify", "-n", "git", "-f", "/tmp/allowed", "-I", "user"}, false},
		{[]string{"-Y", "find-principals", "-f", "/tmp/allowed", "-s", "/tmp/sig"}, false},
		{[]string{"-Yverify", "-n", "git"}, false},
		{[]string{"--", "-Y", "sign"}, false},
		{[]string{"-lf", "/tmp/k.pub"}, false},
	}

	for _, tc := range tests {
		if got := isSignOperation(tc.args); got != tc.want {
			t.Errorf("isSignOperation(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestReadsFromStdin(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{[]string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub", "/tmp/buf"}, false},
		{[]string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub"}, true},
		{[]string{"-Y", "sign", "-U", "-n", "git", "-f", "/tmp/k.pub"}, true},
		{[]string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub", "-"}, true},
		{[]string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub", "--", "-weird-file"}, false},
	}

	for _, tc := range tests {
		if got := readsFromStdin(tc.args); got != tc.want {
			t.Errorf("readsFromStdin(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func newTestDeps(t *testing.T, mode string, stdin io.Reader, stdout, stderr, prompt *bytes.Buffer) (runtimeDeps, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test executable: %v", err)
	}
	counterPath := filepath.Join(t.TempDir(), "attempts")
	t.Setenv(envFakeMode, mode)
	t.Setenv(envFakeCounter, counterPath)

	return runtimeDeps{
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
		openPromptWriter: func() (io.Writer, func()) {
			return prompt, func() {}
		},
		sshKeygenBin:      exe,
		promptDelay:       30 * time.Millisecond,
		minTimeoutElapsed: 40 * time.Millisecond,
		maxAttempts:       3,
		now:               time.Now,
	}, counterPath
}

func readAttempts(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read attempt counter: %v", err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("parse attempt counter %q: %v", string(data), err)
	}
	return n
}

func TestPassthroughVerify(t *testing.T) {
	var stdout, stderr, prompt bytes.Buffer
	deps, _ := newTestDeps(t, "passthrough", strings.NewReader(""), &stdout, &stderr, &prompt)

	code := run(context.Background(), []string{"-Y", "verify", "-n", "git"}, deps)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "verify-ok:-Y verify -n git") {
		t.Errorf("unexpected stdout: %q", stdout.String())
	}
	if prompt.Len() != 0 {
		t.Errorf("expected no prompt for verify, got: %q", prompt.String())
	}
}

func TestFastSignShowsNoPrompt(t *testing.T) {
	var stdout, stderr, prompt bytes.Buffer
	deps, counter := newTestDeps(t, "fast-sign", strings.NewReader(""), &stdout, &stderr, &prompt)
	deps.promptDelay = 200 * time.Millisecond

	code := run(context.Background(), []string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub", "/tmp/buf"}, deps)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if prompt.Len() != 0 {
		t.Errorf("expected no prompt for cached touch, got: %q", prompt.String())
	}
	if got := readAttempts(t, counter); got != 1 {
		t.Errorf("attempts = %d, want 1", got)
	}
}

func TestSlowSignShowsWaitingPrompt(t *testing.T) {
	var stdout, stderr, prompt bytes.Buffer
	deps, _ := newTestDeps(t, "slow-sign", strings.NewReader(""), &stdout, &stderr, &prompt)

	code := run(context.Background(), []string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub", "/tmp/buf"}, deps)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(prompt.String(), "Waiting for YubiKey touch (attempt 1/3)...") {
		t.Errorf("expected waiting prompt, got: %q", prompt.String())
	}
}

func TestRetryAfterTouchTimeoutFileArg(t *testing.T) {
	var stdout, stderr, prompt bytes.Buffer
	deps, counter := newTestDeps(t, "timeout-then-ok-file", strings.NewReader(""), &stdout, &stderr, &prompt)

	code := run(context.Background(), []string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub", "/tmp/buf"}, deps)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if got := readAttempts(t, counter); got != 2 {
		t.Errorf("attempts = %d, want 2", got)
	}
	if stderr.Len() != 0 {
		t.Errorf("expected failed attempt stderr to be suppressed on retry success, got: %q", stderr.String())
	}
	if !strings.Contains(prompt.String(), "retrying (2/3)") {
		t.Errorf("expected retry prompt, got: %q", prompt.String())
	}
	if !strings.Contains(stdout.String(), "retried") {
		t.Errorf("unexpected stdout: %q", stdout.String())
	}
}

func TestRetryAfterTouchTimeoutStdin(t *testing.T) {
	var stdout, stderr, prompt bytes.Buffer
	deps, counter := newTestDeps(t, "timeout-then-ok-stdin", strings.NewReader("hello-commit\n"), &stdout, &stderr, &prompt)

	code := run(context.Background(), []string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub"}, deps)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if got := readAttempts(t, counter); got != 2 {
		t.Errorf("attempts = %d, want 2", got)
	}
	if stdout.String() != "signed:hello-commit\n" {
		t.Errorf("stdout = %q, want %q", stdout.String(), "signed:hello-commit\n")
	}
}

func TestImmediateRefusedDoesNotRetryAndPrintsHint(t *testing.T) {
	var stdout, stderr, prompt bytes.Buffer
	deps, counter := newTestDeps(t, "immediate-refused", strings.NewReader(""), &stdout, &stderr, &prompt)
	deps.minTimeoutElapsed = 5 * time.Second

	code := run(context.Background(), []string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub", "/tmp/buf"}, deps)
	if code != 255 {
		t.Fatalf("exit code = %d, want 255", code)
	}
	if got := readAttempts(t, counter); got != 1 {
		t.Errorf("attempts = %d, want 1", got)
	}
	if !strings.Contains(stderr.String(), "unlock-ssh-keys") {
		t.Errorf("expected unlock-ssh-keys hint in stderr, got: %q", stderr.String())
	}
}

func TestExhaustedTimeoutRetriesReturnsErrorWithoutUnlockHint(t *testing.T) {
	var stdout, stderr, prompt bytes.Buffer
	deps, counter := newTestDeps(t, "always-timeout", strings.NewReader(""), &stdout, &stderr, &prompt)

	code := run(context.Background(), []string{"-Y", "sign", "-n", "git", "-f", "/tmp/k.pub", "/tmp/buf"}, deps)
	if code != 255 {
		t.Fatalf("exit code = %d, want 255", code)
	}
	if got := readAttempts(t, counter); got != 3 {
		t.Errorf("attempts = %d, want 3", got)
	}
	if !strings.Contains(stderr.String(), "attempt 3: agent refused operation") {
		t.Errorf("expected last attempt stderr, got: %q", stderr.String())
	}
	if strings.Contains(stderr.String(), "unlock-ssh-keys") {
		t.Errorf("did not expect unlock-ssh-keys hint on touch timeout, got: %q", stderr.String())
	}
}

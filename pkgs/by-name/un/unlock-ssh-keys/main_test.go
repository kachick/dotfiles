package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatchesPassphrasePrompt(t *testing.T) {
	keyPath := "/home/user/.ssh/id_mldsa44_ed25519"

	valid := []string{
		"Enter passphrase for key '/home/user/.ssh/id_mldsa44_ed25519':",
		"Enter passphrase for key '/home/user/.ssh/id_mldsa44_ed25519': ",
		"Enter passphrase for /home/user/.ssh/id_mldsa44_ed25519:",
		"Enter passphrase for /home/user/.ssh/id_mldsa44_ed25519: ",
		`Enter passphrase for "/home/user/.ssh/id_mldsa44_ed25519":`,
		`Enter passphrase for "/home/user/.ssh/id_mldsa44_ed25519": `,
	}
	for _, prompt := range valid {
		if !matchesPassphrasePrompt(prompt, keyPath) {
			t.Errorf("expected prompt %q to match %q", prompt, keyPath)
		}
	}

	invalid := []string{
		"",
		"Enter PIN for PKCS#11:",
		"Enter passphrase for PKCS#11: ",
		"user@example.com's password: ",
		"Are you sure you want to continue connecting (yes/no/[fingerprint])? ",
		"Enter passphrase for key '/home/user/.ssh/other_key': ",
		"Enter passphrase (empty for no passphrase): ",
	}
	for _, prompt := range invalid {
		if matchesPassphrasePrompt(prompt, keyPath) {
			t.Errorf("expected prompt %q to be rejected", prompt)
		}
	}
}

func TestFirstLine(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "single line", in: "secret", want: "secret"},
		{name: "trailing LF", in: "secret\n", want: "secret"},
		{name: "trailing CRLF", in: "secret\r\n", want: "secret"},
		{name: "multiline metadata", in: "secret\nuser: alice\n", want: "secret"},
		{name: "empty", in: "", want: ""},
		{name: "leading newline", in: "\nsecret\n", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(firstLine([]byte(tc.in)))
			if got != tc.want {
				t.Errorf("firstLine(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFlagValidationAndErrors(t *testing.T) {
	baseDeps := func(env map[string]string, stderr *bytes.Buffer) runtimeDeps {
		return runtimeDeps{
			stdin:   strings.NewReader(""),
			stdout:  io.Discard,
			stderr:  stderr,
			environ: func() []string { return mapToEnv(env) },
			getenv:  func(k string) string { return env[k] },
			homeDir: func() (string, error) { return "/tmp/fakehome", nil },
		}
	}

	t.Run("help exits zero", func(t *testing.T) {
		var stderr bytes.Buffer
		code := run([]string{"--help"}, baseDeps(nil, &stderr))
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "--signing-only") || !strings.Contains(stderr.String(), "--login-only") {
			t.Errorf("help output missing expected flags: %s", stderr.String())
		}
	})

	t.Run("mutually exclusive flags", func(t *testing.T) {
		var stderr bytes.Buffer
		code := run([]string{"--signing-only", "--login-only"}, baseDeps(map[string]string{"SSH_AUTH_SOCK": "/tmp/agent"}, &stderr))
		if code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
	})

	t.Run("unexpected positional argument", func(t *testing.T) {
		var stderr bytes.Buffer
		code := run([]string{"extra"}, baseDeps(map[string]string{"SSH_AUTH_SOCK": "/tmp/agent"}, &stderr))
		if code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
	})

	t.Run("missing SSH_AUTH_SOCK fails closed", func(t *testing.T) {
		var stderr bytes.Buffer
		code := run([]string{"--login-only"}, baseDeps(map[string]string{}, &stderr))
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "SSH_AUTH_SOCK") {
			t.Errorf("expected SSH_AUTH_SOCK error, got: %s", stderr.String())
		}
	})
}

func TestAskpassSocketServesOnceAndRejectsWrongPrompt(t *testing.T) {
	keyPath := "/home/user/.ssh/id_mldsa44_ed25519"
	sockPath, cleanup, err := servePassphraseOnce([]byte("correct-horse"), t.TempDir())
	if err != nil {
		t.Fatalf("servePassphraseOnce: %v", err)
	}
	defer cleanup()

	// Wrong prompt must exit non-zero without consuming the one-shot socket.
	var out, errOut bytes.Buffer
	if code := runAskpass([]string{"Enter PIN for PKCS#11: "}, sockPath, keyPath, &out, &errOut); code != 1 {
		t.Fatalf("wrong prompt exit code = %d, want 1", code)
	}
	if out.Len() != 0 {
		t.Fatalf("wrong prompt wrote stdout: %q", out.String())
	}

	// Matching prompt consumes the passphrase once.
	out.Reset()
	errOut.Reset()
	if code := runAskpass([]string{"Enter passphrase for " + keyPath + ": "}, sockPath, keyPath, &out, &errOut); code != 0 {
		t.Fatalf("matching prompt exit code = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	if out.String() != "correct-horse\n" {
		t.Fatalf("stdout = %q, want %q", out.String(), "correct-horse\n")
	}

	// A second caller must be rejected because the listener closed after the first read.
	out.Reset()
	errOut.Reset()
	if code := runAskpass([]string{"Enter passphrase for " + keyPath + ": "}, sockPath, keyPath, &out, &errOut); code != 1 {
		t.Fatalf("second askpass call exit code = %d, want 1", code)
	}
	if out.Len() != 0 {
		t.Fatalf("second call unexpectedly wrote stdout: %q", out.String())
	}
}

func TestUnlockSigningDisablesAskpass(t *testing.T) {
	tmpDir := t.TempDir()
	fakeLib := filepath.Join(tmpDir, "libykcs11.so")
	if err := os.WriteFile(fakeLib, []byte("stub"), 0o600); err != nil {
		t.Fatalf("write fake lib: %v", err)
	}

	logFile := filepath.Join(tmpDir, "ssh-add.log")
	fakeSSHAdd := filepath.Join(tmpDir, "ssh-add")
	script := fmt.Sprintf(`#!/bin/sh
printf 'args=%%s|require=%%s|askpass=%%s\n' "$*" "${SSH_ASKPASS_REQUIRE:-<unset>}" "${SSH_ASKPASS:-<unset>}" >> %q
if [ "${1:-}" = "-e" ]; then
  exit 1
fi
exit 0
`, logFile)
	if err := os.WriteFile(fakeSSHAdd, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ssh-add: %v", err)
	}

	env := map[string]string{
		"PATH":                os.Getenv("PATH"),
		"SSH_AUTH_SOCK":       filepath.Join(tmpDir, "agent.sock"),
		"SSH_ASKPASS":         "/bad/askpass",
		"SSH_ASKPASS_REQUIRE": "force",
	}
	var stderr bytes.Buffer
	deps := runtimeDeps{
		stdin:     strings.NewReader(""),
		stdout:    io.Discard,
		stderr:    &stderr,
		environ:   func() []string { return mapToEnv(env) },
		getenv:    func(k string) string { return env[k] },
		homeDir:   func() (string, error) { return tmpDir, nil },
		sshAddBin: fakeSSHAdd,
	}

	code := run([]string{"--signing-only", "--pkcs11-lib", fakeLib}, deps)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, stderr.String())
	}

	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 ssh-add calls, got %d:\n%s", len(lines), string(rawLog))
	}
	wantRemove := fmt.Sprintf("args=-e %s|require=never|askpass=<unset>", fakeLib)
	wantAdd := fmt.Sprintf("args=-s %s|require=never|askpass=<unset>", fakeLib)
	if lines[0] != wantRemove {
		t.Errorf("first call = %q, want %q", lines[0], wantRemove)
	}
	if lines[1] != wantAdd {
		t.Errorf("second call = %q, want %q", lines[1], wantAdd)
	}
}

func mapToEnv(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

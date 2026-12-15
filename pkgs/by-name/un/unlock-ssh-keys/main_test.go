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
		if !strings.Contains(stderr.String(), "--signing-only") ||
			!strings.Contains(stderr.String(), "--login-only") ||
			!strings.Contains(stderr.String(), "--signing-key") {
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

func TestRunCachesSharedPassageEntryAcrossKeys(t *testing.T) {
	tmpDir := t.TempDir()
	loginKey := filepath.Join(tmpDir, "id_mldsa44_ed25519")
	signingKey := filepath.Join(tmpDir, "id_ecdsa_p384_signing")
	for _, p := range []string{loginKey, signingKey} {
		if err := os.WriteFile(p, []byte("stub"), 0o600); err != nil {
			t.Fatalf("write fake key %s: %v", p, err)
		}
	}

	logFile := filepath.Join(tmpDir, "calls.log")
	deps := fakeKeyUnlockDeps(t, tmpDir, logFile)

	var stderr bytes.Buffer
	deps.stderr = &stderr
	code := run([]string{"--key", loginKey, "--signing-key", signingKey}, deps)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, stderr.String())
	}

	got := readNonEmptyLines(t, logFile)
	want := []string{
		"passage:ssh/passphrase",
		"ssh-add:" + loginKey,
		"ssh-add:" + signingKey,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}

func TestRunSupportsSeparateSigningPassageEntry(t *testing.T) {
	tmpDir := t.TempDir()
	loginKey := filepath.Join(tmpDir, "id_mldsa44_ed25519")
	signingKey := filepath.Join(tmpDir, "id_ecdsa_p384_signing")
	for _, p := range []string{loginKey, signingKey} {
		if err := os.WriteFile(p, []byte("stub"), 0o600); err != nil {
			t.Fatalf("write fake key %s: %v", p, err)
		}
	}

	logFile := filepath.Join(tmpDir, "calls.log")
	deps := fakeKeyUnlockDeps(t, tmpDir, logFile)

	var stderr bytes.Buffer
	deps.stderr = &stderr
	code := run([]string{
		"--key", loginKey,
		"--signing-key", signingKey,
		"--passage-entry", "ssh/login",
		"--signing-passage-entry", "ssh/signing",
	}, deps)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, stderr.String())
	}

	got := readNonEmptyLines(t, logFile)
	want := []string{
		"passage:ssh/login",
		"ssh-add:" + loginKey,
		"passage:ssh/signing",
		"ssh-add:" + signingKey,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}

func fakeKeyUnlockDeps(t *testing.T, tmpDir, logFile string) runtimeDeps {
	t.Helper()

	fakeSSHKeygen := filepath.Join(tmpDir, "ssh-keygen")
	keygenScript := `#!/bin/sh
printf '256 SHA256:fp-%s test@host (KEY)\n' "$(basename "$2")"
`
	if err := os.WriteFile(fakeSSHKeygen, []byte(keygenScript), 0o700); err != nil {
		t.Fatalf("write fake ssh-keygen: %v", err)
	}

	fakePassage := filepath.Join(tmpDir, "passage")
	passageScript := fmt.Sprintf(`#!/bin/sh
printf 'passage:%%s\n' "$2" >> %q
printf 'test-passphrase\n'
`, logFile)
	if err := os.WriteFile(fakePassage, []byte(passageScript), 0o700); err != nil {
		t.Fatalf("write fake passage: %v", err)
	}

	fakeSSHAdd := filepath.Join(tmpDir, "ssh-add")
	sshAddScript := fmt.Sprintf(`#!/bin/sh
if [ "${1:-}" = "-l" ]; then
  exit 1
fi
printf 'ssh-add:%%s\n' "$1" >> %q
exit 0
`, logFile)
	if err := os.WriteFile(fakeSSHAdd, []byte(sshAddScript), 0o700); err != nil {
		t.Fatalf("write fake ssh-add: %v", err)
	}

	env := map[string]string{
		"PATH":          os.Getenv("PATH"),
		"SSH_AUTH_SOCK": filepath.Join(tmpDir, "agent.sock"),
	}
	return runtimeDeps{
		stdin:        strings.NewReader(""),
		stdout:       io.Discard,
		stderr:       io.Discard,
		environ:      func() []string { return mapToEnv(env) },
		getenv:       func(k string) string { return env[k] },
		homeDir:      func() (string, error) { return tmpDir, nil },
		executable:   func() (string, error) { return "/bin/true", nil },
		sshAddBin:    fakeSSHAdd,
		sshKeygenBin: fakeSSHKeygen,
		passageBin:   fakePassage,
	}
}

func readNonEmptyLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

func mapToEnv(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

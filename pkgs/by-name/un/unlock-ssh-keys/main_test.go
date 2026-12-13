package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv(envAskpassSock) != "" {
		os.Exit(run(os.Args[1:], defaultDeps()))
	}
	os.Exit(m.Run())
}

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

func TestUnlockLoginWithRealSSHAgent(t *testing.T) {
	for _, bin := range []string{"ssh-agent", "ssh-add", "ssh-keygen"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not found in PATH", bin)
		}
	}

	tmpDir := t.TempDir()
	agentSock := startTestSSHAgent(t)

	passphrase := "battery-staple-test-passphrase"
	keyPath := filepath.Join(tmpDir, "id_mldsa44_ed25519")
	keygenCmd := exec.Command("ssh-keygen", "-t", "mldsa44-ed25519", "-N", passphrase, "-f", keyPath, "-q")
	if out, err := keygenCmd.CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen failed: %v (%s)", err, string(out))
	}

	countFile := filepath.Join(tmpDir, "passage.count")
	secretFile := filepath.Join(tmpDir, "passage.secret")
	if err := os.WriteFile(secretFile, []byte(passphrase+"\nnotes: extra metadata\n"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}

	fakePassage := filepath.Join(tmpDir, "passage")
	passageScript := fmt.Sprintf(`#!/bin/sh
if [ "$1" != "show" ] || [ "$2" != "ssh/passphrase" ]; then
  echo "unexpected passage args: $*" >&2
  exit 1
fi
printf 'x\n' >> %q
cat %q
`, countFile, secretFile)
	if err := os.WriteFile(fakePassage, []byte(passageScript), 0o700); err != nil {
		t.Fatalf("write fake passage: %v", err)
	}

	env := map[string]string{
		"PATH":          os.Getenv("PATH"),
		"HOME":          tmpDir,
		"SSH_AUTH_SOCK": agentSock,
	}
	newDeps := func(stderr *bytes.Buffer) runtimeDeps {
		return runtimeDeps{
			stdin:        strings.NewReader(""),
			stdout:       io.Discard,
			stderr:       stderr,
			environ:      func() []string { return mapToEnv(env) },
			getenv:       func(k string) string { return env[k] },
			homeDir:      func() (string, error) { return tmpDir, nil },
			executable:   os.Executable,
			sshAddBin:    "ssh-add",
			sshKeygenBin: "ssh-keygen",
			passageBin:   fakePassage,
		}
	}

	// First run loads the key into ssh-agent via passage + one-shot askpass socket.
	var stderr1 bytes.Buffer
	if code := run([]string{"--login-only", "--key", keyPath}, newDeps(&stderr1)); code != 0 {
		t.Fatalf("first unlock failed with code %d (stderr: %s)", code, stderr1.String())
	}
	if count := countLines(t, countFile); count != 1 {
		t.Fatalf("passage invocations after first run = %d, want 1", count)
	}

	loaded, err := isKeyLoaded(keyPath, newDeps(&bytes.Buffer{}))
	if err != nil || !loaded {
		t.Fatalf("expected key to be loaded in ssh-agent (loaded=%v, err=%v)", loaded, err)
	}

	// Second run detects the loaded key and skips passage.
	var stderr2 bytes.Buffer
	if code := run([]string{"--login-only", "--key", keyPath}, newDeps(&stderr2)); code != 0 {
		t.Fatalf("second unlock failed with code %d (stderr: %s)", code, stderr2.String())
	}
	if count := countLines(t, countFile); count != 1 {
		t.Fatalf("passage invocations after second run = %d, want 1 (should skip)", count)
	}
	if !strings.Contains(stderr2.String(), "skipping passage") {
		t.Errorf("expected skip message on second run, got: %s", stderr2.String())
	}

	// Clear agent and verify a wrong passphrase fails cleanly instead of looping.
	clearCmd := exec.Command("ssh-add", "-D")
	clearCmd.Env = mapToEnv(env)
	if out, err := clearCmd.CombinedOutput(); err != nil {
		t.Fatalf("ssh-add -D failed: %v (%s)", err, string(out))
	}
	if err := os.WriteFile(secretFile, []byte("wrong-passphrase\n"), 0o600); err != nil {
		t.Fatalf("write wrong secret: %v", err)
	}

	var stderr3 bytes.Buffer
	if code := run([]string{"--login-only", "--key", keyPath}, newDeps(&stderr3)); code == 0 {
		t.Fatalf("expected failure with wrong passphrase, got exit 0")
	}
	loaded, err = isKeyLoaded(keyPath, newDeps(&bytes.Buffer{}))
	if err != nil || loaded {
		t.Fatalf("expected key to remain unloaded after wrong passphrase (loaded=%v, err=%v)", loaded, err)
	}
}

func startTestSSHAgent(t *testing.T) string {
	t.Helper()
	// Use a short socket path under os.TempDir() to stay under the Unix domain sun_path limit.
	sockDir, err := os.MkdirTemp("", "usk-agent-")
	if err != nil {
		t.Fatalf("create agent temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	sockPath := filepath.Join(sockDir, "a")
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "ssh-agent", "-D", "-a", sockPath)
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start ssh-agent: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, dialErr := net.DialTimeout("unix", sockPath, 100*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return sockPath
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for ssh-agent socket at %s", sockPath)
	return ""
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return 0
	}
	return len(strings.Split(trimmed, "\n"))
}

func mapToEnv(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

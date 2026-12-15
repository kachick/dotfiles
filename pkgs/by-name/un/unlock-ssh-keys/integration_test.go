//go:build integration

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

func TestUnlockKeysWithRealSSHAgent(t *testing.T) {
	tmpDir := t.TempDir()
	agentSock := startTestSSHAgent(t)

	passphrase := "battery-staple-test-passphrase"
	loginKeyPath := filepath.Join(tmpDir, "id_mldsa44_ed25519")
	signingKeyPath := filepath.Join(tmpDir, "id_ecdsa_p384_signing")

	for _, args := range [][]string{
		{"-t", "mldsa44-ed25519", "-N", passphrase, "-f", loginKeyPath, "-q"},
		{"-t", "ecdsa", "-b", "384", "-N", passphrase, "-f", signingKeyPath, "-q"},
	} {
		keygenCmd := exec.Command("ssh-keygen", args...)
		if out, err := keygenCmd.CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen %v failed: %v (%s)", args, err, string(out))
		}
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

	// First run loads both keys into ssh-agent with a single passage call.
	var stderr1 bytes.Buffer
	if code := run([]string{"--key", loginKeyPath, "--signing-key", signingKeyPath}, newDeps(&stderr1)); code != 0 {
		t.Fatalf("first unlock failed with code %d (stderr: %s)", code, stderr1.String())
	}
	if count := countLines(t, countFile); count != 1 {
		t.Fatalf("passage invocations after first run = %d, want 1", count)
	}

	for _, keyPath := range []string{loginKeyPath, signingKeyPath} {
		loaded, err := isKeyLoaded(keyPath, newDeps(&bytes.Buffer{}))
		if err != nil || !loaded {
			t.Fatalf("expected key %s to be loaded in ssh-agent (loaded=%v, err=%v)", keyPath, loaded, err)
		}
	}

	// Second run detects both loaded keys and skips passage.
	var stderr2 bytes.Buffer
	if code := run([]string{"--key", loginKeyPath, "--signing-key", signingKeyPath}, newDeps(&stderr2)); code != 0 {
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
	if code := run([]string{"--signing-only", "--signing-key", signingKeyPath}, newDeps(&stderr3)); code == 0 {
		t.Fatalf("expected failure with wrong passphrase, got exit 0")
	}
	loaded, err := isKeyLoaded(signingKeyPath, newDeps(&bytes.Buffer{}))
	if err != nil || loaded {
		t.Fatalf("expected signing key to remain unloaded after wrong passphrase (loaded=%v, err=%v)", loaded, err)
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

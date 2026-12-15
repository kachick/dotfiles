//go:build integration

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRealSSHKeygenSignAndVerify(t *testing.T) {
	tmpDir := t.TempDir()
	keyPath := filepath.Join(tmpDir, "id_mldsa44_ed25519")
	keygenCmd := exec.Command("ssh-keygen", "-t", "mldsa44-ed25519", "-N", "", "-f", keyPath, "-q")
	if out, err := keygenCmd.CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen failed: %v (%s)", err, string(out))
	}

	pubKey, err := os.ReadFile(keyPath + ".pub")
	if err != nil {
		t.Fatalf("read public key: %v", err)
	}
	allowedSigners := filepath.Join(tmpDir, "allowed_signers")
	if err := os.WriteFile(allowedSigners, []byte("test@example.com namespaces=\"git\" "+string(pubKey)), 0o600); err != nil {
		t.Fatalf("write allowed_signers: %v", err)
	}

	newRealDeps := func(stdin io.Reader, stdout, stderr, prompt *bytes.Buffer) runtimeDeps {
		return runtimeDeps{
			stdin:  stdin,
			stdout: stdout,
			stderr: stderr,
			openPromptWriter: func() (io.Writer, func()) {
				return prompt, func() {}
			},
			sshKeygenBin:      "ssh-keygen",
			promptDelay:       defaultPromptDelay,
			minTimeoutElapsed: defaultMinTimeoutElapsed,
			maxAttempts:       defaultMaxAttempts,
			now:               time.Now,
		}
	}

	// Sign via stdin (pipeline path) and verify via passthrough.
	var signOut, signErr, prompt bytes.Buffer
	payload := "commit payload\n"
	code := run(
		context.Background(),
		[]string{"-Y", "sign", "-n", "git", "-f", keyPath},
		newRealDeps(strings.NewReader(payload), &signOut, &signErr, &prompt),
	)
	if code != 0 {
		t.Fatalf("stdin sign failed with code %d (stderr=%q)", code, signErr.String())
	}
	if !strings.Contains(signOut.String(), "-----BEGIN SSH SIGNATURE-----") {
		t.Fatalf("expected SSH signature output, got: %q", signOut.String())
	}

	sigFile := filepath.Join(tmpDir, "stdin.sig")
	if err := os.WriteFile(sigFile, signOut.Bytes(), 0o600); err != nil {
		t.Fatalf("write signature file: %v", err)
	}

	var verifyOut, verifyErr, verifyPrompt bytes.Buffer
	code = run(
		context.Background(),
		[]string{"-Y", "verify", "-f", allowedSigners, "-I", "test@example.com", "-n", "git", "-s", sigFile},
		newRealDeps(strings.NewReader(payload), &verifyOut, &verifyErr, &verifyPrompt),
	)
	if code != 0 {
		t.Fatalf("verify failed with code %d (stderr=%q)", code, verifyErr.String())
	}

	// Sign via file argument (Git commit path).
	bufFile := filepath.Join(tmpDir, "git_buffer")
	if err := os.WriteFile(bufFile, []byte(payload), 0o600); err != nil {
		t.Fatalf("write git buffer: %v", err)
	}
	var fileSignOut, fileSignErr, filePrompt bytes.Buffer
	code = run(
		context.Background(),
		[]string{"-Y", "sign", "-n", "git", "-f", keyPath, bufFile},
		newRealDeps(strings.NewReader(""), &fileSignOut, &fileSignErr, &filePrompt),
	)
	if code != 0 {
		t.Fatalf("file sign failed with code %d (stderr=%q)", code, fileSignErr.String())
	}
	if _, err := os.Stat(bufFile + ".sig"); err != nil {
		t.Fatalf("expected .sig file to be created: %v", err)
	}
}

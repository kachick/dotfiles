package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultPassageEntry      = "ssh/passphrase"
	defaultLoginKeyRelPath   = ".ssh/id_mldsa44_ed25519"
	defaultSigningKeyRelPath = ".ssh/id_ecdsa_p384_signing"

	envAskpassSock = "UNLOCK_SSH_KEYS_ASKPASS_SOCK"
	envAskpassKey  = "UNLOCK_SSH_KEYS_ASKPASS_KEY"
)

type options struct {
	signingOnly         bool
	loginOnly           bool
	passageEntry        string
	signingPassageEntry string
	keyPath             string
	signingKeyPath      string
}

type keyTarget struct {
	label        string
	path         string
	passageEntry string
}

type runtimeDeps struct {
	stdin        io.Reader
	stdout       io.Writer
	stderr       io.Writer
	environ      func() []string
	getenv       func(string) string
	homeDir      func() (string, error)
	executable   func() (string, error)
	sshAddBin    string
	sshKeygenBin string
	passageBin   string
}

func defaultDeps() runtimeDeps {
	return runtimeDeps{
		stdin:        os.Stdin,
		stdout:       os.Stdout,
		stderr:       os.Stderr,
		environ:      os.Environ,
		getenv:       os.Getenv,
		homeDir:      os.UserHomeDir,
		executable:   os.Executable,
		sshAddBin:    "ssh-add",
		sshKeygenBin: "ssh-keygen",
		passageBin:   "passage",
	}
}

func main() {
	os.Exit(run(os.Args[1:], defaultDeps()))
}

func run(args []string, deps runtimeDeps) int {
	if sockPath := deps.getenv(envAskpassSock); sockPath != "" {
		return runAskpass(args, sockPath, deps.getenv(envAskpassKey), deps.stdout, deps.stderr)
	}

	homeDir, err := deps.homeDir()
	if err != nil {
		fmt.Fprintf(deps.stderr, "Error: resolve home directory: %v\n", err)
		return 1
	}

	defaultLoginKey := filepath.Join(homeDir, defaultLoginKeyRelPath)
	defaultSigningKey := filepath.Join(homeDir, defaultSigningKeyRelPath)

	var opts options
	fs := flag.NewFlagSet("unlock-ssh-keys", flag.ContinueOnError)
	fs.SetOutput(deps.stderr)
	fs.BoolVar(&opts.signingOnly, "signing-only", false, "only load the SSH Git signing key")
	fs.BoolVar(&opts.loginOnly, "login-only", false, "only load the SSH login key")
	fs.StringVar(&opts.passageEntry, "passage-entry", defaultPassageEntry, "passage entry holding the SSH login key passphrase")
	fs.StringVar(&opts.signingPassageEntry, "signing-passage-entry", "", "passage entry holding the SSH Git signing key passphrase (defaults to --passage-entry)")
	fs.StringVar(&opts.keyPath, "key", defaultLoginKey, "path to the SSH login private key")
	fs.StringVar(&opts.signingKeyPath, "signing-key", defaultSigningKey, "path to the SSH Git signing private key")
	fs.Usage = func() {
		fmt.Fprintf(deps.stderr, "Usage: unlock-ssh-keys [options]\n\n")
		fmt.Fprintf(deps.stderr, "Load the SSH login key and Git signing key into ssh-agent via passage.\n")
		fmt.Fprintf(deps.stderr, "Skips passage for keys already loaded in ssh-agent.\n\n")
		fmt.Fprintf(deps.stderr, "Options:\n")
		fmt.Fprintf(deps.stderr, "  --signing-only                   only load the SSH Git signing key\n")
		fmt.Fprintf(deps.stderr, "  --login-only                     only load the SSH login key\n")
		fmt.Fprintf(deps.stderr, "  --passage-entry string           passage entry for the SSH login key (default %q)\n", defaultPassageEntry)
		fmt.Fprintf(deps.stderr, "  --signing-passage-entry string   passage entry for the SSH Git signing key (defaults to --passage-entry)\n")
		fmt.Fprintf(deps.stderr, "  --key string                     path to the SSH login private key (default %q)\n", defaultLoginKey)
		fmt.Fprintf(deps.stderr, "  --signing-key string             path to the SSH Git signing private key (default %q)\n", defaultSigningKey)
		fmt.Fprintf(deps.stderr, "  --help                           show this help message\n")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if fs.NArg() != 0 {
		fmt.Fprintf(deps.stderr, "Error: unexpected positional arguments\n")
		fs.Usage()
		return 2
	}
	if opts.signingOnly && opts.loginOnly {
		fmt.Fprintf(deps.stderr, "Error: --signing-only and --login-only cannot be used together\n")
		return 2
	}

	opts.keyPath = expandTilde(opts.keyPath, homeDir)
	opts.signingKeyPath = expandTilde(opts.signingKeyPath, homeDir)
	signingPassageEntry := opts.signingPassageEntry
	if signingPassageEntry == "" {
		signingPassageEntry = opts.passageEntry
	}

	if deps.getenv("SSH_AUTH_SOCK") == "" {
		fmt.Fprintf(deps.stderr, "Error: SSH_AUTH_SOCK is not set; start ssh-agent first\n")
		return 1
	}

	var targets []keyTarget
	if !opts.signingOnly {
		targets = append(targets, keyTarget{
			label:        "SSH login key",
			path:         opts.keyPath,
			passageEntry: opts.passageEntry,
		})
	}
	if !opts.loginOnly {
		targets = append(targets, keyTarget{
			label:        "SSH Git signing key",
			path:         opts.signingKeyPath,
			passageEntry: signingPassageEntry,
		})
	}

	if err := unlockKeys(targets, deps); err != nil {
		fmt.Fprintf(deps.stderr, "Error: %v\n", err)
		return 1
	}

	return 0
}

func expandTilde(path, homeDir string) string {
	if path == "~" {
		return homeDir
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(homeDir, path[2:])
	}
	return path
}

func unlockKeys(targets []keyTarget, deps runtimeDeps) error {
	// Cache passphrases per passage entry for this run so sharing one entry
	// across login and signing keys only requires a single FIDO2 touch.
	passphrases := make(map[string][]byte)
	defer func() {
		for k, v := range passphrases {
			clear(v)
			delete(passphrases, k)
		}
	}()

	var exePath string
	for _, target := range targets {
		if _, err := os.Stat(target.path); err != nil {
			return fmt.Errorf("%s not found at %s: %w", target.label, target.path, err)
		}

		loaded, err := isKeyLoaded(target.path, deps)
		if err != nil {
			return err
		}
		if loaded {
			fmt.Fprintf(deps.stderr, "%s is already loaded in ssh-agent; skipping passage.\n", target.label)
			continue
		}

		passphrase, cached := passphrases[target.passageEntry]
		if !cached {
			fmt.Fprintf(deps.stderr, "Unlocking %s via passage (%s)...\n", target.label, target.passageEntry)
			passphrase, err = readPassphraseFromPassage(target.passageEntry, deps)
			if err != nil {
				return err
			}
			passphrases[target.passageEntry] = passphrase
		} else {
			fmt.Fprintf(deps.stderr, "Unlocking %s...\n", target.label)
		}

		if exePath == "" {
			exePath, err = deps.executable()
			if err != nil {
				return fmt.Errorf("resolve executable path: %w", err)
			}
		}

		if err := addKeyWithPassphrase(target, passphrase, exePath, deps); err != nil {
			return err
		}
	}

	return nil
}

func addKeyWithPassphrase(target keyTarget, passphrase []byte, exePath string, deps runtimeDeps) error {
	// Serve the passphrase once over an owner-only Unix socket instead of
	// passing secrets through environment variables or temporary files.
	sockPath, cleanup, err := servePassphraseOnce(passphrase, deps.getenv("XDG_RUNTIME_DIR"))
	if err != nil {
		return err
	}
	defer cleanup()

	addCmd := exec.Command(deps.sshAddBin, target.path)
	addCmd.Env = sanitizeAskpassEnv(deps.environ(), map[string]string{
		"SSH_ASKPASS":         exePath,
		"SSH_ASKPASS_REQUIRE": "force",
		envAskpassSock:        sockPath,
		envAskpassKey:         target.path,
	})
	addCmd.Stdout = deps.stdout
	addCmd.Stderr = deps.stderr
	if err := addCmd.Run(); err != nil {
		return fmt.Errorf("load %s: %w", target.label, err)
	}
	return nil
}

func isKeyLoaded(keyPath string, deps runtimeDeps) (bool, error) {
	baseEnv := sanitizeAskpassEnv(deps.environ(), map[string]string{
		"SSH_ASKPASS_REQUIRE": "never",
	})

	keygenCmd := exec.Command(deps.sshKeygenBin, "-lf", keyPath)
	keygenCmd.Env = baseEnv
	keygenOut, err := keygenCmd.CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("inspect SSH key fingerprint (%s): %w (%s)", keyPath, err, strings.TrimSpace(string(keygenOut)))
	}
	fingerprint, ok := parseFingerprint(string(keygenOut))
	if !ok {
		return false, fmt.Errorf("parse SSH key fingerprint from ssh-keygen output (%s)", keyPath)
	}

	listCmd := exec.Command(deps.sshAddBin, "-l")
	listCmd.Env = baseEnv
	listOut, err := listCmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return false, nil
		}
		return false, fmt.Errorf("query ssh-agent identities: %w (%s)", err, strings.TrimSpace(string(listOut)))
	}

	return agentHasFingerprint(string(listOut), fingerprint), nil
}

func parseFingerprint(line string) (string, bool) {
	first := strings.TrimSpace(strings.SplitN(line, "\n", 2)[0])
	fields := strings.Fields(first)
	if len(fields) < 2 {
		return "", false
	}
	return fields[1], true
}

func agentHasFingerprint(agentListOutput, target string) bool {
	for line := range strings.SplitSeq(agentListOutput, "\n") {
		if fp, ok := parseFingerprint(line); ok && fp == target {
			return true
		}
	}
	return false
}

func readPassphraseFromPassage(entry string, deps runtimeDeps) ([]byte, error) {
	if strings.TrimSpace(entry) == "" {
		return nil, errors.New("passage entry must not be empty")
	}

	var stdout bytes.Buffer
	cmd := exec.Command(deps.passageBin, "show", entry)
	cmd.Stdin = deps.stdin
	cmd.Stdout = &stdout
	cmd.Stderr = deps.stderr
	if err := cmd.Run(); err != nil {
		clear(stdout.Bytes())
		return nil, fmt.Errorf("read passphrase from passage (%s): %w", entry, err)
	}

	raw := stdout.Bytes()
	line := firstLine(raw)
	result := bytes.Clone(line)
	clear(raw)

	if len(result) == 0 {
		return nil, fmt.Errorf("passage entry %q is empty", entry)
	}
	return result, nil
}

func firstLine(raw []byte) []byte {
	line, _, _ := bytes.Cut(raw, []byte{'\n'})
	return bytes.TrimSuffix(line, []byte{'\r'})
}

func servePassphraseOnce(passphrase []byte, runtimeDir string) (string, func(), error) {
	baseDir := chooseSocketBaseDir(runtimeDir)
	tmpDir, err := os.MkdirTemp(baseDir, "usk-")
	if err != nil {
		return "", nil, fmt.Errorf("create askpass socket directory: %w", err)
	}
	if err := os.Chmod(tmpDir, 0o700); err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", nil, fmt.Errorf("chmod askpass socket directory: %w", err)
	}

	sockPath := filepath.Join(tmpDir, "s")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", nil, fmt.Errorf("listen on askpass socket: %w", err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.RemoveAll(tmpDir)
		return "", nil, fmt.Errorf("chmod askpass socket: %w", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, acceptErr := ln.Accept()
		// Close immediately so a wrong passphrase cannot loop or serve a second caller.
		_ = ln.Close()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		if err := verifyPeerUID(conn); err != nil {
			return
		}
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_, _ = conn.Write(passphrase)
	}()

	cleanup := func() {
		_ = ln.Close()
		<-done
		_ = os.RemoveAll(tmpDir)
	}
	return sockPath, cleanup, nil
}

func chooseSocketBaseDir(runtimeDir string) string {
	// Keep the final Unix socket path well below the 104-byte sun_path limit.
	const maxBaseLen = 75
	if runtimeDir != "" && len(runtimeDir) <= maxBaseLen {
		if info, err := os.Stat(runtimeDir); err == nil && info.IsDir() {
			return runtimeDir
		}
	}
	return os.TempDir()
}

func runAskpass(args []string, sockPath, expectedKey string, stdout, stderr io.Writer) int {
	if len(args) != 1 || expectedKey == "" {
		return 1
	}
	if !matchesPassphrasePrompt(args[0], expectedKey) {
		return 1
	}

	conn, err := net.DialTimeout("unix", sockPath, 5*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "unlock-ssh-keys askpass: connect failed: %v\n", err)
		return 1
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	passphrase, err := io.ReadAll(io.LimitReader(conn, 64*1024))
	if err != nil || len(passphrase) == 0 {
		clear(passphrase)
		return 1
	}
	defer clear(passphrase)

	if _, err := stdout.Write(passphrase); err != nil {
		return 1
	}
	if _, err := io.WriteString(stdout, "\n"); err != nil {
		return 1
	}
	return 0
}

// matchesPassphrasePrompt allows only local key passphrase prompts across
// ssh, ssh-add, and ssh-keygen so SSH_ASKPASS_REQUIRE=force never answers
// remote password or host-key prompts.
func matchesPassphrasePrompt(prompt, keyPath string) bool {
	trimmed := strings.TrimSuffix(prompt, " ")
	switch trimmed {
	case fmt.Sprintf("Enter passphrase for key '%s':", keyPath),
		fmt.Sprintf("Enter passphrase for %s:", keyPath),
		fmt.Sprintf("Enter passphrase for %q:", keyPath):
		return true
	default:
		return false
	}
}

func sanitizeAskpassEnv(base []string, overrides map[string]string) []string {
	drop := map[string]struct{}{
		"SSH_ASKPASS":         {},
		"SSH_ASKPASS_REQUIRE": {},
		envAskpassSock:        {},
		envAskpassKey:         {},
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if _, skip := drop[k]; skip {
			continue
		}
		out = append(out, entry)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

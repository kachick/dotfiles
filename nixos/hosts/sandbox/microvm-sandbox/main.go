package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kachick/dotfiles/internal/safeguard"
)

const (
	portStart          = 2221
	portEnd            = 2320
	bootTimeoutSeconds = 30
	ephemeralKeyName   = "id_mldsa44_ed25519"
)

var validNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

const usageText = `Usage:
  microvm-sandbox                       # Interactive TUI menu
  microvm-sandbox menu
  microvm-sandbox console [--allow-net]
  microvm-sandbox up [--plain] [--mount <DIR>] [--read-only] [--allow-net] <NAME>
  microvm-sandbox exec [NAME] -- <COMMAND...>
  microvm-sandbox ssh [NAME]
  microvm-sandbox status
  microvm-sandbox down [NAME|--all]
`

type upOptions struct {
	name     string
	plain    bool
	mountDir string
	readOnly bool
	allowNet bool
}

type patchOptions struct {
	name     string
	port     int
	stateDir string
	authDir  string
	mountDir string
	readOnly bool
	allowNet bool
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		if isTerminalFile(os.Stdin) && isTerminal(stdout) {
			return cmdMenu(stdout, stderr)
		}
		_, _ = io.WriteString(stderr, usageText)
		return errors.New("missing subcommand")
	}

	subcommand := args[0]
	rest := args[1:]

	switch subcommand {
	case "-h", "--help", "help":
		_, err := io.WriteString(stdout, usageText)
		return err
	case "menu":
		return cmdMenu(stdout, stderr)
	case "_preview":
		return cmdPreview(rest, stdout)
	case "console":
		return cmdConsole(rest)
	case "up":
		return cmdUp(rest, stdout, stderr)
	case "exec":
		return cmdExec(rest)
	case "ssh":
		return cmdSSH(rest)
	case "status":
		return cmdStatus(stdout)
	case "down":
		return cmdDown(rest, stdout)
	default:
		_, _ = io.WriteString(stderr, usageText)
		return fmt.Errorf("unknown subcommand: %s", subcommand)
	}
}

func microvmRunPath() (string, error) {
	p := os.Getenv("MICROVM_RUN")
	if p == "" {
		return "", errors.New("MICROVM_RUN is not set or not executable")
	}
	info, err := os.Stat(p)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return "", errors.New("MICROVM_RUN is not set or not executable")
	}
	return p, nil
}

func stateRoot() string {
	if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" {
		return filepath.Join(rt, "microvm-sandbox")
	}
	return filepath.Join(fmt.Sprintf("/run/user/%d", os.Getuid()), "microvm-sandbox")
}

func safeStateDirFor(root, name string) (string, error) {
	if err := validateName(name); err != nil {
		return "", err
	}
	return safeguard.SafeChildPath(root, name)
}

func validateName(name string) error {
	if name == "." || name == ".." || !validNamePattern.MatchString(name) {
		return fmt.Errorf("invalid instance name: %s", name)
	}
	return nil
}

func validateMountPath(dir string) (string, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve mount path %q: %w", dir, err)
	}
	if strings.ContainsAny(absDir, "',\r\n") {
		return "", fmt.Errorf("mount path contains unsupported characters: %q", absDir)
	}
	info, err := os.Stat(absDir)
	if err != nil {
		return "", fmt.Errorf("stat mount path %q: %w", absDir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("mount path is not a directory: %q", absDir)
	}
	return absDir, nil
}

func readPID(pidFile string) (int, bool) {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func isRunning(pidFile string) bool {
	pid, ok := readPID(pidFile)
	if !ok {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func portInUse(root string, port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return true
	}
	_ = ln.Close()

	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	portStr := strconv.Itoa(port)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		data, err := os.ReadFile(filepath.Join(dir, "ssh.port"))
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(data)) == portStr && isRunning(filepath.Join(dir, "qemu.pid")) {
			return true
		}
	}
	return false
}

func findFreePort(root string) (int, error) {
	for port := portStart; port <= portEnd; port++ {
		if !portInUse(root, port) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no free local port in %d-%d", portStart, portEnd)
}

// Keep ControlPath inside the instance stateDir so restarted instances never hit stale sockets.
// Use the per-instance ephemeral key when present so automated exec calls do not need ssh-agent prompts.
func sshBaseArgs(stateDir string, port int) []string {
	args := []string{
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR",
		"-o", "ControlMaster=auto",
		"-o", "ControlPersist=10m",
		"-o", "ControlPath=" + filepath.Join(stateDir, "ssh.sock"),
		"-o", "PasswordAuthentication=no",
		"-o", "ConnectTimeout=5",
		"-p", strconv.Itoa(port),
	}
	keyPath := filepath.Join(stateDir, ephemeralKeyName)
	if _, err := os.Stat(keyPath); err == nil {
		args = append(args, "-i", keyPath, "-o", "IdentitiesOnly=yes")
	}
	return args
}

// Generate a passphrase-less ML-DSA hybrid keypair inside stateDir (mode 0700)
// and copy only the public key into a separate read-only share directory so the
// guest can never read the private key.
func generateEphemeralSSHKey(stateDir string) (string, error) {
	keygenBin, err := exec.LookPath("ssh-keygen")
	if err != nil {
		return "", err
	}
	keyPath := filepath.Join(stateDir, ephemeralKeyName)
	cmd := exec.Command(keygenBin, "-q", "-t", "mldsa44-ed25519", "-N", "", "-C", "microvm-sandbox", "-f", keyPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("generate ephemeral ssh key: %w: %s", err, strings.TrimSpace(string(out)))
	}
	pubData, err := os.ReadFile(keyPath + ".pub")
	if err != nil {
		return "", fmt.Errorf("read ephemeral ssh public key: %w", err)
	}
	authDir := filepath.Join(stateDir, "ssh-auth")
	if err := os.MkdirAll(authDir, 0o755); err != nil {
		return "", fmt.Errorf("create ssh-auth share dir: %w", err)
	}
	if err := os.WriteFile(filepath.Join(authDir, "authorized_keys"), pubData, 0o644); err != nil {
		return "", fmt.Errorf("write ssh-auth authorized_keys: %w", err)
	}
	return authDir, nil
}

// Build an RFC 1123 hostname accepted by systemd.hostname=.
func guestHostname(name string) string {
	const (
		prefix = "sandbox-"
		maxLen = 63
	)
	var labels []string
	for part := range strings.SplitSeq(name, ".") {
		part = strings.ReplaceAll(part, "_", "-")
		part = strings.Trim(part, "-")
		if part != "" {
			labels = append(labels, part)
		}
	}
	if len(labels) == 0 {
		return "sandbox"
	}
	host := prefix + strings.Join(labels, ".")
	if len(host) > maxLen {
		host = strings.TrimRight(host[:maxLen], "-.")
	}
	return host
}

func patchConsoleRunnerContent(src string, allowNet bool) (string, error) {
	if allowNet {
		return src, nil
	}
	const netdevToken = "-netdev 'user,id=net0'"
	if !strings.Contains(src, netdevToken) {
		return "", fmt.Errorf("unexpected microvm-run format; missing token: %s", netdevToken)
	}
	return strings.Replace(src, netdevToken, "-netdev 'user,id=net0,restrict=on'", 1), nil
}

func patchRunnerContent(src string, opts patchOptions) (string, error) {
	if err := validateName(opts.name); err != nil {
		return "", err
	}
	if strings.ContainsAny(opts.stateDir, "',\r\n") {
		return "", fmt.Errorf("state dir contains unsupported characters: %q", opts.stateDir)
	}
	if opts.authDir != "" && strings.ContainsAny(opts.authDir, "',\r\n") {
		return "", fmt.Errorf("auth dir contains unsupported characters: %q", opts.authDir)
	}
	if opts.mountDir != "" && strings.ContainsAny(opts.mountDir, "',\r\n") {
		return "", fmt.Errorf("mount path contains unsupported characters: %q", opts.mountDir)
	}

	const netdevToken = "-netdev 'user,id=net0'"
	requiredTokens := []string{
		"-name sandbox",
		"-chardev 'stdio,id=stdio,signal=off'",
		"-serial chardev:stdio",
		"-append '",
		netdevToken,
	}

	for _, token := range requiredTokens {
		if !strings.Contains(src, token) {
			return "", fmt.Errorf("unexpected microvm-run format; missing token: %s", token)
		}
	}

	out := src
	out = strings.Replace(out, "-name sandbox", fmt.Sprintf("-name 'sandbox-%s'", opts.name), 1)
	out = strings.Replace(out, "-chardev 'stdio,id=stdio,signal=off'", "", 1)
	out = strings.Replace(
		out,
		"-serial chardev:stdio",
		fmt.Sprintf("-serial 'file:%s/console.log' -daemonize -pidfile '%s/qemu.pid'", opts.stateDir, opts.stateDir),
		1,
	)
	// systemd.hostname= overrides static /etc/hostname during early boot without rebuilding the NixOS image.
	out = strings.Replace(
		out,
		"-append '",
		fmt.Sprintf("-append 'systemd.hostname=%s ", guestHostname(opts.name)),
		1,
	)

	// Default to SLiRP restrict=on (Tier A containment) so guest code cannot reach
	// host 127.0.0.1, LAN, or Tailscale. Host-to-guest SSH hostfwd still works.
	netdevReplacement := fmt.Sprintf("-netdev 'user,id=net0,restrict=on,hostfwd=tcp:127.0.0.1:%d-:22'", opts.port)
	if opts.allowNet {
		netdevReplacement = fmt.Sprintf("-netdev 'user,id=net0,hostfwd=tcp:127.0.0.1:%d-:22'", opts.port)
	}
	if opts.authDir != "" {
		authShare := fmt.Sprintf(
			"-fsdev 'local,id=fs_ssh_auth,path=%s,security_model=none,readonly=true' -device 'virtio-9p-pci,fsdev=fs_ssh_auth,mount_tag=ssh-auth' ",
			opts.authDir,
		)
		netdevReplacement = authShare + netdevReplacement
	}
	if opts.mountDir != "" {
		workspaceShare := fmt.Sprintf(
			"-fsdev 'local,id=fs_workspace,path=%s,security_model=none,readonly=%t' -device 'virtio-9p-pci,fsdev=fs_workspace,mount_tag=workspace' ",
			opts.mountDir,
			opts.readOnly,
		)
		netdevReplacement = workspaceShare + netdevReplacement
	}
	out = strings.Replace(out, netdevToken, netdevReplacement, 1)

	return out, nil
}

func parseConsoleArgs(args []string) (bool, error) {
	fs := flag.NewFlagSet("console", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var allowNet bool
	fs.BoolVar(&allowNet, "allow-net", false, "enable unrestricted SLiRP networking (also exposes host 127.0.0.1, LAN, and Tailscale)")

	if err := fs.Parse(args); err != nil {
		return false, err
	}
	if fs.NArg() > 0 {
		return false, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return allowNet, nil
}

func parseUpArgs(args []string) (upOptions, error) {
	fs := flag.NewFlagSet("up", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts upOptions
	fs.BoolVar(&opts.plain, "plain", false, "no-op (plain mode is now the default)")
	fs.StringVar(&opts.mountDir, "mount", "", "host directory to mount at /home/visitor/workspace")
	fs.BoolVar(&opts.readOnly, "read-only", false, "mount --mount directory read-only")
	fs.BoolVar(&opts.allowNet, "allow-net", false, "enable unrestricted SLiRP networking (also exposes host 127.0.0.1, LAN, and Tailscale)")

	if err := fs.Parse(args); err != nil {
		return upOptions{}, err
	}
	if fs.NArg() == 0 {
		return upOptions{}, errors.New("missing instance name")
	}
	if fs.NArg() > 1 {
		return upOptions{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args()[1:], " "))
	}
	if opts.readOnly && opts.mountDir == "" {
		return upOptions{}, errors.New("--read-only requires --mount")
	}

	opts.name = fs.Arg(0)
	if err := validateName(opts.name); err != nil {
		return upOptions{}, err
	}
	opts.plain = true
	return opts, nil
}

func parseExecArgs(args []string) (string, []string, error) {
	if len(args) == 0 {
		return "", nil, errors.New("missing command after '--'")
	}

	var name string
	var cmd []string
	if args[0] == "--" {
		cmd = args[1:]
	} else {
		name = args[0]
		if len(args) < 2 || args[1] != "--" {
			return "", nil, errors.New("expected '--' before command")
		}
		cmd = args[2:]
	}

	if len(cmd) == 0 {
		return "", nil, errors.New("missing command after '--'")
	}
	if name != "" {
		if err := validateName(name); err != nil {
			return "", nil, err
		}
	}
	return name, cmd, nil
}

func cmdConsole(args []string) error {
	runPath, err := microvmRunPath()
	if err != nil {
		return err
	}
	allowNet, err := parseConsoleArgs(args)
	if err != nil {
		return err
	}
	if allowNet {
		return syscall.Exec(runPath, []string{runPath}, os.Environ())
	}

	rawRunner, err := os.ReadFile(runPath)
	if err != nil {
		return err
	}
	patched, err := patchConsoleRunnerContent(string(rawRunner), false)
	if err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp("", "microvm-sandbox-console-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()
	patchedRunner := filepath.Join(tmpDir, "microvm-run")
	if err := os.WriteFile(patchedRunner, []byte(patched), 0o700); err != nil {
		return err
	}
	cmd := exec.Command(patchedRunner)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func cmdUp(args []string, stdout, stderr io.Writer) error {
	runPath, err := microvmRunPath()
	if err != nil {
		return err
	}

	opts, err := parseUpArgs(args)
	if err != nil {
		return err
	}

	if opts.mountDir != "" {
		absDir, err := validateMountPath(opts.mountDir)
		if err != nil {
			return err
		}
		opts.mountDir = absDir
	}

	root := stateRoot()
	stateDir, err := safeStateDirFor(root, opts.name)
	if err != nil {
		return err
	}
	pidFile := filepath.Join(stateDir, "qemu.pid")
	portFile := filepath.Join(stateDir, "ssh.port")

	if isRunning(pidFile) {
		pid, _ := readPID(pidFile)
		portStr := "unknown"
		if data, err := os.ReadFile(portFile); err == nil {
			portStr = strings.TrimSpace(string(data))
		}
		_, err := fmt.Fprintf(stdout, "already running %s (pid=%d, port=%s)\n", opts.name, pid, portStr)
		return err
	}

	_ = os.RemoveAll(stateDir)
	// Restrict stateDir so other local users cannot read the per-instance SSH private key or control socket.
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}

	authDir, err := generateEphemeralSSHKey(stateDir)
	if err != nil {
		_ = os.RemoveAll(stateDir)
		return err
	}

	port, err := findFreePort(root)
	if err != nil {
		_ = os.RemoveAll(stateDir)
		return err
	}
	if err := os.WriteFile(portFile, []byte(fmt.Sprintf("%d\n", port)), 0o644); err != nil {
		_ = os.RemoveAll(stateDir)
		return err
	}

	rawRunner, err := os.ReadFile(runPath)
	if err != nil {
		_ = os.RemoveAll(stateDir)
		return err
	}

	patched, err := patchRunnerContent(string(rawRunner), patchOptions{
		name:     opts.name,
		port:     port,
		stateDir: stateDir,
		authDir:  authDir,
		mountDir: opts.mountDir,
		readOnly: opts.readOnly,
		allowNet: opts.allowNet,
	})
	if err != nil {
		_ = os.RemoveAll(stateDir)
		return err
	}

	patchedRunner := filepath.Join(stateDir, "microvm-run")
	if err := os.WriteFile(patchedRunner, []byte(patched), 0o755); err != nil {
		_ = os.RemoveAll(stateDir)
		return err
	}

	startCmd := exec.Command(patchedRunner)
	startCmd.Stdout = stdout
	startCmd.Stderr = stderr
	if err := startCmd.Run(); err != nil {
		_ = os.RemoveAll(stateDir)
		return err
	}

	// Probe the SSH banner instead of running ssh BatchMode auth so `up` succeeds
	// before a passphrase-protected key is loaded into ssh-agent and never triggers
	// sshd failed-auth rate limits.
	return waitForSSHBoot(root, opts.name, stateDir, port, bootTimeoutSeconds, time.Second, probeSSHBanner, stdout, stderr)
}

func waitForSSHBoot(
	root, name, stateDir string,
	port int,
	attempts int,
	interval time.Duration,
	probe func(addr string, timeout time.Duration) bool,
	stdout, stderr io.Writer,
) error {
	pidFile := filepath.Join(stateDir, "qemu.pid")
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for range attempts {
		if !isRunning(pidFile) {
			printConsoleTail(filepath.Join(stateDir, "console.log"), stderr)
			_ = os.RemoveAll(stateDir)
			return fmt.Errorf("instance '%s' exited during boot", name)
		}
		if probe(addr, 2*time.Second) {
			pid, _ := readPID(pidFile)
			_, err := fmt.Fprintf(stdout, "started %s (pid=%d, port=%d)\n", name, pid, port)
			return err
		}
		time.Sleep(interval)
	}

	printConsoleTail(filepath.Join(stateDir, "console.log"), stderr)
	if err := stopInstance(root, name, io.Discard); err != nil {
		return fmt.Errorf("timed out waiting for SSH on %s (127.0.0.1:%d); cleanup failed: %w", name, port, err)
	}
	return fmt.Errorf("timed out waiting for SSH on %s (127.0.0.1:%d)", name, port)
}

func probeSSHBanner(addr string, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false
	}
	defer func() {
		_ = conn.Close()
	}()
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return false
	}
	return strings.HasPrefix(line, "SSH-")
}

func printConsoleTail(path string, w io.Writer) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	_, _ = io.WriteString(w, strings.Join(lines, "\n")+"\n")
}

func requireRunningPort(root, name string) (int, error) {
	stateDir, err := safeStateDirFor(root, name)
	if err != nil {
		return 0, err
	}
	if !isRunning(filepath.Join(stateDir, "qemu.pid")) {
		return 0, fmt.Errorf("instance '%s' is not running", name)
	}
	data, err := os.ReadFile(filepath.Join(stateDir, "ssh.port"))
	if err != nil {
		return 0, fmt.Errorf("missing ssh.port for instance '%s'", name)
	}
	port, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || port <= 0 {
		return 0, fmt.Errorf("invalid ssh.port for instance '%s'", name)
	}
	return port, nil
}

func cmdExec(args []string) error {
	name, cmdArgs, err := parseExecArgs(args)
	if err != nil {
		return err
	}
	root := stateRoot()
	if name == "" {
		instances, err := listRunningInstances(root)
		if err != nil {
			return err
		}
		name, err = selectInstance(instances, "exec> ", "no running microvm-sandbox instances")
		if err != nil {
			return err
		}
	}
	stateDir, err := safeStateDirFor(root, name)
	if err != nil {
		return err
	}
	port, err := requireRunningPort(root, name)
	if err != nil {
		return err
	}
	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		return err
	}
	argv := append([]string{"ssh"}, sshBaseArgs(stateDir, port)...)
	argv = append(argv, "-o", "BatchMode=yes", "visitor@127.0.0.1", "--")
	argv = append(argv, cmdArgs...)
	return syscall.Exec(sshBin, argv, os.Environ())
}

type instanceInfo struct {
	name    string
	running bool
	pid     int
	port    int
}

func listInstances(root string) ([]instanceInfo, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var instances []instanceInfo
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		dir := filepath.Join(root, name)
		inst := instanceInfo{name: name}
		if data, err := os.ReadFile(filepath.Join(dir, "ssh.port")); err == nil {
			if port, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && port > 0 {
				inst.port = port
			}
		}
		pidFile := filepath.Join(dir, "qemu.pid")
		if isRunning(pidFile) {
			inst.running = true
			if pid, ok := readPID(pidFile); ok {
				inst.pid = pid
			}
		}
		instances = append(instances, inst)
	}
	return instances, nil
}

func listRunningInstances(root string) ([]instanceInfo, error) {
	all, err := listInstances(root)
	if err != nil {
		return nil, err
	}
	var running []instanceInfo
	for _, inst := range all {
		if inst.running && inst.port > 0 {
			running = append(running, inst)
		}
	}
	return running, nil
}

func formatInstanceRow(inst instanceInfo) string {
	state := "stopped"
	pidStr := "-"
	if inst.running {
		state = "running"
		if inst.pid > 0 {
			pidStr = strconv.Itoa(inst.pid)
		}
	}
	portStr := "-"
	if inst.port > 0 {
		portStr = strconv.Itoa(inst.port)
	}
	return fmt.Sprintf("%-20s %-10s %-10s %s", inst.name, state, pidStr, portStr)
}

func pickInstanceWithFzf(instances []instanceInfo, prompt, fzfBin string) (string, error) {
	return pickInstanceWithCommand(instances, prompt, func(args ...string) *exec.Cmd {
		return exec.Command(fzfBin, args...)
	})
}

func pickInstanceWithCommand(instances []instanceInfo, prompt string, makeCmd func(args ...string) *exec.Cmd) (string, error) {
	if len(instances) == 0 {
		return "", errors.New("no microvm-sandbox instances")
	}

	var input strings.Builder
	for _, inst := range instances {
		input.WriteString(formatInstanceRow(inst))
		input.WriteByte('\n')
	}

	header := fmt.Sprintf("%-20s %-10s %-10s %s", "NAME", "STATE", "PID", "PORT")
	cmd := makeCmd("--reverse", "--prompt", prompt, "--header", header)
	cmd.Stdin = strings.NewReader(input.String())
	cmd.Stderr = os.Stderr

	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) == 0 {
		return "", errors.New("no instance selected")
	}
	return fields[0], nil
}

func selectInstance(instances []instanceInfo, prompt, emptyErr string) (string, error) {
	if len(instances) == 0 {
		return "", errors.New(emptyErr)
	}
	fzfBin, err := exec.LookPath("fzf")
	if err != nil {
		return "", err
	}
	name, err := pickInstanceWithFzf(instances, prompt, fzfBin)
	if err != nil {
		return "", err
	}
	if err := validateName(name); err != nil {
		return "", err
	}
	return name, nil
}

func sshInstance(root, name string) error {
	stateDir, err := safeStateDirFor(root, name)
	if err != nil {
		return err
	}
	port, err := requireRunningPort(root, name)
	if err != nil {
		return err
	}
	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		return err
	}
	argv := append([]string{"ssh"}, sshBaseArgs(stateDir, port)...)
	argv = append(argv, "visitor@127.0.0.1")
	return syscall.Exec(sshBin, argv, os.Environ())
}

func cmdSSH(args []string) error {
	root := stateRoot()
	var name string
	if len(args) > 0 {
		name = args[0]
		if err := validateName(name); err != nil {
			return err
		}
	} else {
		instances, err := listRunningInstances(root)
		if err != nil {
			return err
		}
		name, err = selectInstance(instances, "ssh> ", "no running microvm-sandbox instances")
		if err != nil {
			return err
		}
	}
	return sshInstance(root, name)
}

func cmdStatus(stdout io.Writer) error {
	instances, err := listInstances(stateRoot())
	if err != nil {
		return err
	}
	if len(instances) == 0 {
		_, err := io.WriteString(stdout, "No microvm-sandbox instances.\n")
		return err
	}

	_, _ = fmt.Fprintf(stdout, "%-20s %-10s %-10s %s\n", "NAME", "STATE", "PID", "PORT")
	for _, inst := range instances {
		_, _ = fmt.Fprintln(stdout, formatInstanceRow(inst))
	}
	return nil
}

func stopInstance(root, name string, stdout io.Writer) error {
	stateDir, err := safeStateDirFor(root, name)
	if err != nil {
		return err
	}
	info, err := os.Stat(stateDir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("instance '%s' is not found", name)
	}

	pidFile := filepath.Join(stateDir, "qemu.pid")
	if pid, ok := readPID(pidFile); ok && isRunning(pidFile) {
		_ = syscall.Kill(pid, syscall.SIGTERM)
		for range 25 {
			if !isRunning(pidFile) {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if isRunning(pidFile) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}

	// Ensure read-only empty dir can be removed cleanly.
	_ = os.Chmod(filepath.Join(stateDir, "empty"), 0o755)
	if err := os.RemoveAll(stateDir); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "stopped %s\n", name)
	return err
}

func stopAllInstances(root string, stdout io.Writer) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := validateName(entry.Name()); err != nil {
			continue
		}
		if err := stopInstance(root, entry.Name(), stdout); err != nil {
			return err
		}
	}
	return nil
}

func cmdDown(args []string, stdout io.Writer) error {
	if len(args) > 1 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(args[1:], " "))
	}

	root := stateRoot()
	if len(args) == 0 {
		instances, err := listInstances(root)
		if err != nil {
			return err
		}
		name, err := selectInstance(instances, "down> ", "no microvm-sandbox instances")
		if err != nil {
			return err
		}
		return stopInstance(root, name, stdout)
	}

	if args[0] == "--all" {
		return stopAllInstances(root, stdout)
	}

	name := args[0]
	if err := validateName(name); err != nil {
		return err
	}
	return stopInstance(root, name, stdout)
}

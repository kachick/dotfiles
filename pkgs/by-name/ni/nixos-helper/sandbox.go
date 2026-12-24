package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type sandboxEnv struct {
	stdout     io.Writer
	cmdOutput  func(name string, args ...string) ([]byte, error)
	runCmd     func(name string, args ...string) error
	cmdExitOK  func(name string, args ...string) bool
	probeTCP   func(addr string, timeout time.Duration) bool
	statUID    func(path string) (int, bool, error)
	lchown     func(path string, uid, gid int) error
	sleep      func(time.Duration)
	virtioGlob string
	passwdPath string
	homeDir    string
}

func defaultSandboxEnv() sandboxEnv {
	return sandboxEnv{
		stdout: os.Stdout,
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			return exec.Command(name, args...).Output()
		},
		runCmd: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			return cmd.Run()
		},
		cmdExitOK: func(name string, args ...string) bool {
			return exec.Command(name, args...).Run() == nil
		},
		probeTCP: func(addr string, timeout time.Duration) bool {
			conn, err := net.DialTimeout("tcp", addr, timeout)
			if err != nil {
				return false
			}
			_ = conn.Close()
			return true
		},
		statUID: func(path string) (int, bool, error) {
			info, err := os.Stat(path)
			if err != nil {
				if os.IsNotExist(err) {
					return 0, false, nil
				}
				return 0, false, err
			}
			if !info.IsDir() {
				return 0, false, nil
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return 0, false, errors.New("stat result missing unix Stat_t")
			}
			return int(st.Uid), true, nil
		},
		lchown:     os.Lchown,
		sleep:      time.Sleep,
		virtioGlob: "/sys/bus/virtio/devices/*/mount_tag",
		passwdPath: "/etc/passwd",
		homeDir:    "/home/visitor",
	}
}

func hasVirtioTag(globPattern, tagName string) (bool, error) {
	tagFiles, err := filepath.Glob(globPattern)
	if err != nil {
		return false, fmt.Errorf("globbing virtio mount tags: %w", err)
	}
	for _, tagFile := range tagFiles {
		data, err := os.ReadFile(tagFile)
		if err != nil {
			continue
		}
		cleaned := string(bytes.ReplaceAll(data, []byte{0}, nil))
		if cleaned == tagName {
			return true, nil
		}
	}
	return false, nil
}

func runSandboxMountWorkspace(args []string, e sandboxEnv) error {
	fs := flag.NewFlagSet("sandbox-mount-workspace", flag.ContinueOnError)
	mountBin := fs.String("mount", "mount", "path to mount binary")
	target := fs.String("target", "/home/visitor/workspace", "mount destination path")
	tagName := fs.String("tag", "workspace", "virtio 9p mount tag")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	found, err := hasVirtioTag(e.virtioGlob, *tagName)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if err := os.MkdirAll(*target, 0o755); err != nil {
		return fmt.Errorf("creating mount target %s: %w", *target, err)
	}
	return e.runCmd(
		*mountBin,
		"-t", "9p",
		"-o", "trans=virtio,version=9p2000.L,msize=104857600",
		*tagName,
		*target,
	)
}

func runSandboxInstallSSHKey(args []string, e sandboxEnv) error {
	fs := flag.NewFlagSet("sandbox-install-ssh-key", flag.ContinueOnError)
	mountBin := fs.String("mount", "mount", "path to mount binary")
	umountBin := fs.String("umount", "umount", "path to umount binary")
	tagName := fs.String("tag", "ssh-auth", "virtio 9p mount tag")
	dest := fs.String("dest", "/run/microvm-sandbox/authorized_keys", "destination authorized_keys file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	found, err := hasVirtioTag(e.virtioGlob, *tagName)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	tmpDir, err := os.MkdirTemp("", "sandbox-ssh-auth-*")
	if err != nil {
		return fmt.Errorf("creating temporary mount dir: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	if err := e.runCmd(
		*mountBin,
		"-t", "9p",
		"-o", "trans=virtio,version=9p2000.L,ro",
		*tagName,
		tmpDir,
	); err != nil {
		return fmt.Errorf("mounting %s: %w", *tagName, err)
	}
	defer func() {
		_ = e.runCmd(*umountBin, tmpDir)
	}()

	data, err := os.ReadFile(filepath.Join(tmpDir, "authorized_keys"))
	if err != nil {
		return fmt.Errorf("reading authorized_keys from %s: %w", *tagName, err)
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(*dest), 0o755); err != nil {
		return fmt.Errorf("creating dir for %s: %w", *dest, err)
	}
	if err := os.WriteFile(*dest, []byte(trimmed+"\n"), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", *dest, err)
	}
	return nil
}

func rewritePasswdUID(passwdContent, user string, newUID int) (updated string, oldUID int, changed bool, err error) {
	lines := strings.Split(passwdContent, "\n")
	prefix := user + ":x:"
	for i, line := range lines {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 4 {
			return "", 0, false, fmt.Errorf("malformed passwd entry for %s", user)
		}
		parsedUID, parseErr := strconv.Atoi(fields[2])
		if parseErr != nil {
			return "", 0, false, fmt.Errorf("invalid UID %q for %s: %w", fields[2], user, parseErr)
		}
		if parsedUID == newUID {
			return passwdContent, parsedUID, false, nil
		}
		fields[2] = strconv.Itoa(newUID)
		lines[i] = strings.Join(fields, ":")
		return strings.Join(lines, "\n"), parsedUID, true, nil
	}
	return "", 0, false, fmt.Errorf("user %q not found in passwd", user)
}

func runSandboxSyncUserUID(args []string, e sandboxEnv) error {
	flagSet := flag.NewFlagSet("sandbox-sync-user-uid", flag.ContinueOnError)
	mountpointBin := flagSet.String("mountpoint", "mountpoint", "path to mountpoint binary")
	user := flagSet.String("user", "visitor", "guest user name")
	if err := flagSet.Parse(args); err != nil {
		return err
	}
	if flagSet.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", flagSet.Args())
	}

	workspaceDir := filepath.Join(e.homeDir, "workspace")
	targetDir := filepath.Join(e.homeDir, "repos", "github.com", "kachick")
	if e.cmdExitOK(*mountpointBin, "-q", workspaceDir) {
		targetDir = workspaceDir
	}

	targetUID, exists, err := e.statUID(targetDir)
	if err != nil {
		return fmt.Errorf("checking %s: %w", targetDir, err)
	}
	if !exists || targetUID == 0 {
		return nil
	}

	passwdBytes, err := os.ReadFile(e.passwdPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", e.passwdPath, err)
	}
	updated, currentUID, changed, err := rewritePasswdUID(string(passwdBytes), *user, targetUID)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}

	if e.stdout != nil {
		fmt.Fprintf(e.stdout, "Synchronizing sandbox user UID from %d to %d to match host directory ownership\n", currentUID, targetUID)
	}
	if err := os.WriteFile(e.passwdPath, []byte(updated), 0o644); err != nil {
		return fmt.Errorf("updating %s: %w", e.passwdPath, err)
	}

	_ = e.lchown(e.homeDir, targetUID, -1)
	_ = e.lchown(filepath.Join(e.homeDir, "repos"), targetUID, -1)

	localDir := filepath.Join(e.homeDir, ".local")
	if info, err := os.Stat(localDir); err == nil && info.IsDir() {
		if err := filepath.WalkDir(localDir, func(p string, _ fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			return e.lchown(p, targetUID, -1)
		}); err != nil {
			return fmt.Errorf("chowning %s: %w", localDir, err)
		}
	}
	return nil
}

func parseDefaultRoute(output string) (gw string, dev string) {
	for line := range strings.SplitSeq(output, "\n") {
		tokens := strings.Fields(line)
		if len(tokens) == 0 || tokens[0] != "default" {
			continue
		}
		var lineGW, lineDev string
		for i := 1; i+1 < len(tokens); i++ {
			switch tokens[i] {
			case "via":
				lineGW = tokens[i+1]
			case "dev":
				lineDev = tokens[i+1]
			}
		}
		if lineGW != "" && lineDev != "" {
			return lineGW, lineDev
		}
	}
	return "", ""
}

func runSandboxHostDNS(args []string, e sandboxEnv) error {
	fs := flag.NewFlagSet("sandbox-host-dns", flag.ContinueOnError)
	ipBin := fs.String("ip", "ip", "path to ip binary")
	iptablesBin := fs.String("iptables", "iptables", "path to iptables binary")
	resolvectlBin := fs.String("resolvectl", "resolvectl", "path to resolvectl binary")
	proxyPort := fs.Int("proxy-port", 5354, "host DNS proxy port")
	attempts := fs.Int("attempts", 50, "maximum route polling attempts")
	interval := fs.Duration("interval", 100*time.Millisecond, "route polling interval")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	for attempt := range *attempts {
		out, err := e.cmdOutput(*ipBin, "-4", "route", "show", "default")
		if err == nil {
			gw, dev := parseDefaultRoute(string(out))
			if gw != "" && dev != "" {
				dest := net.JoinHostPort(gw, strconv.Itoa(*proxyPort))
				if e.probeTCP(dest, time.Second) {
					for _, proto := range []string{"udp", "tcp"} {
						checkArgs := []string{"-t", "nat", "-C", "OUTPUT", "-d", gw, "-p", proto, "--dport", "53", "-j", "DNAT", "--to-destination", dest}
						if !e.cmdExitOK(*iptablesBin, checkArgs...) {
							addArgs := []string{"-t", "nat", "-A", "OUTPUT", "-d", gw, "-p", proto, "--dport", "53", "-j", "DNAT", "--to-destination", dest}
							if err := e.runCmd(*iptablesBin, addArgs...); err != nil {
								return fmt.Errorf("adding iptables %s rule: %w", proto, err)
							}
						}
					}
					if err := e.runCmd(*resolvectlBin, "dns", dev, gw); err != nil {
						return fmt.Errorf("updating resolvectl dns on %s: %w", dev, err)
					}
				}
				return nil
			}
		}
		if attempt+1 < *attempts {
			e.sleep(*interval)
		}
	}
	return nil
}

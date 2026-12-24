package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRunSandboxMountWorkspace(t *testing.T) {
	tmp := t.TempDir()
	devDir := filepath.Join(tmp, "virtio0")
	if err := os.MkdirAll(devDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devDir, "mount_tag"), []byte("workspace\x00"), 0o644); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(tmp, "mnt", "workspace")
	var calls [][]string
	e := defaultSandboxEnv()
	e.virtioGlob = filepath.Join(tmp, "*", "mount_tag")
	e.runCmd = func(name string, args ...string) error {
		calls = append(calls, append([]string{name}, args...))
		return nil
	}

	if err := runSandboxMountWorkspace([]string{"--mount", "/bin/mount", "--target", target}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := [][]string{{
		"/bin/mount", "-t", "9p", "-o", "trans=virtio,version=9p2000.L,msize=104857600", "workspace", target,
	}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("expected target directory to be created: %v", err)
	}
}

func TestRunSandboxInstallSSHKey(t *testing.T) {
	tmp := t.TempDir()
	devDir := filepath.Join(tmp, "virtio1")
	if err := os.MkdirAll(devDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devDir, "mount_tag"), []byte("ssh-auth\x00"), 0o644); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(tmp, "run", "microvm-sandbox", "authorized_keys")
	const sampleKey = "ssh-mldsa44-ed25519 AAAATEST microvm-sandbox"
	var calls [][]string
	e := defaultSandboxEnv()
	e.virtioGlob = filepath.Join(tmp, "*", "mount_tag")
	e.runCmd = func(name string, args ...string) error {
		calls = append(calls, append([]string{name}, args...))
		if name == "/bin/mount" {
			mntDir := args[len(args)-1]
			return os.WriteFile(filepath.Join(mntDir, "authorized_keys"), []byte(sampleKey+"\n"), 0o644)
		}
		return nil
	}

	if err := runSandboxInstallSSHKey([]string{"--mount", "/bin/mount", "--umount", "/bin/umount", "--dest", dest}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("reading dest authorized_keys: %v", err)
	}
	if string(got) != sampleKey+"\n" {
		t.Fatalf("dest content = %q, want %q", string(got), sampleKey+"\n")
	}
	if len(calls) != 2 || calls[0][0] != "/bin/mount" || calls[1][0] != "/bin/umount" {
		t.Fatalf("unexpected mount/umount calls: %v", calls)
	}
}

func TestRunSandboxSyncUserUID(t *testing.T) {
	tmp := t.TempDir()
	homeDir := filepath.Join(tmp, "home", "visitor")
	localFile := filepath.Join(homeDir, ".local", "state", "app.db")
	if err := os.MkdirAll(filepath.Dir(localFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	passwdPath := filepath.Join(tmp, "passwd")
	if err := os.WriteFile(passwdPath, []byte("root:x:0:0::/root:/bin/sh\nvisitor:x:1000:100::/home/visitor:/bin/zsh\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var chowned []string
	var stdout bytes.Buffer
	e := defaultSandboxEnv()
	e.stdout = &stdout
	e.homeDir = homeDir
	e.passwdPath = passwdPath
	e.cmdExitOK = func(name string, args ...string) bool {
		return true
	}
	e.statUID = func(path string) (int, bool, error) {
		if path != filepath.Join(homeDir, "workspace") {
			t.Fatalf("unexpected stat path %q", path)
		}
		return 1001, true, nil
	}
	e.lchown = func(path string, uid, gid int) error {
		if uid != 1001 || gid != -1 {
			t.Fatalf("unexpected lchown(%q, %d, %d)", path, uid, gid)
		}
		chowned = append(chowned, path)
		return nil
	}

	if err := runSandboxSyncUserUID([]string{"--mountpoint", "/bin/mountpoint"}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	gotPasswd, err := os.ReadFile(passwdPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotPasswd), "visitor:x:1001:100:") {
		t.Fatalf("passwd not updated:\n%s", string(gotPasswd))
	}
	if !slices.Contains(chowned, homeDir) || !slices.Contains(chowned, localFile) {
		t.Fatalf("chowned paths missing expected entries: %v", chowned)
	}
}

func TestRunSandboxHostDNS(t *testing.T) {
	t.Run("installs DNAT rules and updates resolvectl when host proxy responds", func(t *testing.T) {
		var calls [][]string
		e := defaultSandboxEnv()
		e.sleep = func(time.Duration) {}
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			return []byte("default via 10.0.2.2 dev eth0 proto dhcp src 10.0.2.15 metric 1024\n"), nil
		}
		e.probeTCP = func(addr string, _ time.Duration) bool {
			return addr == "10.0.2.2:5354"
		}
		e.cmdExitOK = func(name string, args ...string) bool {
			return false
		}
		e.runCmd = func(name string, args ...string) error {
			calls = append(calls, append([]string{name}, args...))
			return nil
		}

		err := runSandboxHostDNS([]string{
			"--ip", "/bin/ip",
			"--iptables", "/bin/iptables",
			"--resolvectl", "/bin/resolvectl",
			"--proxy-port", "5354",
			"--attempts", "3",
			"--interval", "1ms",
		}, e)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := [][]string{
			{"/bin/iptables", "-t", "nat", "-A", "OUTPUT", "-d", "10.0.2.2", "-p", "udp", "--dport", "53", "-j", "DNAT", "--to-destination", "10.0.2.2:5354"},
			{"/bin/iptables", "-t", "nat", "-A", "OUTPUT", "-d", "10.0.2.2", "-p", "tcp", "--dport", "53", "-j", "DNAT", "--to-destination", "10.0.2.2:5354"},
			{"/bin/resolvectl", "dns", "eth0", "10.0.2.2"},
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("leaves DHCP DNS untouched when proxy port is closed", func(t *testing.T) {
		e := defaultSandboxEnv()
		e.sleep = func(time.Duration) {}
		e.cmdOutput = func(string, ...string) ([]byte, error) {
			return []byte("default via 10.0.2.2 dev eth0\n"), nil
		}
		e.probeTCP = func(string, time.Duration) bool { return false }
		e.runCmd = func(string, ...string) error {
			t.Fatal("runCmd should not be called when proxy is unreachable")
			return nil
		}

		if err := runSandboxHostDNS([]string{"--attempts", "2", "--interval", "1ms"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

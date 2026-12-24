package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const sampleMicrovmRun = `#!/bin/bash
exec -a "microvm@sandbox" qemu-system-x86_64 -name sandbox -chardev 'stdio,id=stdio,signal=off' -serial chardev:stdio -append 'console=ttyS0 quiet' -fsdev 'local,id=fs0,path=/nix/store,security_model=none,readonly=true' -device 'virtio-9p-pci,fsdev=fs0,mount_tag=ro-store' -fsdev 'local,id=fs1,path=/run/current-system/sw,security_model=none,readonly=true' -device 'virtio-9p-pci,fsdev=fs1,mount_tag=host-sw' -netdev 'user,id=net0'
`

func TestSSHBaseArgs(t *testing.T) {
	t.Parallel()

	t.Run("uses per-instance control socket without key file", func(t *testing.T) {
		t.Parallel()
		stateDir := t.TempDir()
		got := strings.Join(sshBaseArgs(stateDir, 2221), " ")
		for _, want := range []string{
			"-o ControlMaster=auto",
			"-o ControlPersist=10m",
			"-o ControlPath=" + filepath.Join(stateDir, "ssh.sock"),
			"-p 2221",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("sshBaseArgs() missing %q in %q", want, got)
			}
		}
		if strings.Contains(got, "IdentitiesOnly=yes") {
			t.Errorf("sshBaseArgs() should not set IdentitiesOnly without key file: %q", got)
		}
	})

	t.Run("uses ephemeral key when present", func(t *testing.T) {
		t.Parallel()
		stateDir := t.TempDir()
		keyPath := filepath.Join(stateDir, ephemeralKeyName)
		if err := os.WriteFile(keyPath, []byte("dummy"), 0o600); err != nil {
			t.Fatal(err)
		}
		got := strings.Join(sshBaseArgs(stateDir, 2221), " ")
		for _, want := range []string{
			"-i " + keyPath,
			"-o IdentitiesOnly=yes",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("sshBaseArgs() missing %q in %q", want, got)
			}
		}
	})
}

func TestValidateName(t *testing.T) {
	t.Parallel()

	valid := []string{"default", "fix-lint-a1b2c3", "test_1.2"}
	for _, name := range valid {
		if err := validateName(name); err != nil {
			t.Errorf("validateName(%q) unexpected error: %v", name, err)
		}
	}

	invalid := []string{"", ".", "..", "../escape", "bad name", "foo/bar", "a'b"}
	for _, name := range invalid {
		if err := validateName(name); err == nil {
			t.Errorf("validateName(%q) expected error, got nil", name)
		}
	}
}

func TestGuestHostname(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want string
	}{
		{name: "dev-1", want: "sandbox-dev-1"},
		{name: "fix-lint-a1b2c3", want: "sandbox-fix-lint-a1b2c3"},
		{name: "test_1.2", want: "sandbox-test-1.2"},
		{name: "_foo_..bar-", want: "sandbox-foo.bar"},
		{name: "___", want: "sandbox"},
		{name: strings.Repeat("a", 80), want: "sandbox-" + strings.Repeat("a", 55)},
	}

	for _, tt := range tests {
		if got := guestHostname(tt.name); got != tt.want {
			t.Errorf("guestHostname(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestParseUpArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		args      []string
		want      upOptions
		wantError bool
	}{
		{
			name:      "missing name",
			args:      nil,
			wantError: true,
		},
		{
			name: "named defaults to plain offline",
			args: []string{"test-1"},
			want: upOptions{name: "test-1", plain: true},
		},
		{
			name: "plain without mount",
			args: []string{"--plain", "task-a1b2c3"},
			want: upOptions{name: "task-a1b2c3", plain: true},
		},
		{
			name: "plain with mount",
			args: []string{"--plain", "--mount", "/tmp/wt", "task-a1b2c3"},
			want: upOptions{name: "task-a1b2c3", plain: true, mountDir: "/tmp/wt"},
		},
		{
			name: "mount read-only with allow-net",
			args: []string{"--mount", "/tmp/wt", "--read-only", "--allow-net", "task-a1b2c3"},
			want: upOptions{name: "task-a1b2c3", plain: true, mountDir: "/tmp/wt", readOnly: true, allowNet: true},
		},
		{
			name:      "read-only without mount fails",
			args:      []string{"--read-only", "task-a1b2c3"},
			wantError: true,
		},
		{
			name:      "extra positional arg",
			args:      []string{"--plain", "a", "b"},
			wantError: true,
		},
		{
			name:      "invalid instance name",
			args:      []string{"--plain", "../bad"},
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseUpArgs(tt.args)
			if tt.wantError {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseExecArgs(t *testing.T) {
	t.Parallel()

	name, cmd, err := parseExecArgs([]string{"--", "echo", "hi"})
	if err != nil || name != "" || strings.Join(cmd, " ") != "echo hi" {
		t.Fatalf("unexpected result: name=%q cmd=%v err=%v", name, cmd, err)
	}

	name, cmd, err = parseExecArgs([]string{"task-1", "--", "go", "test"})
	if err != nil || name != "task-1" || strings.Join(cmd, " ") != "go test" {
		t.Fatalf("unexpected result: name=%q cmd=%v err=%v", name, cmd, err)
	}

	for _, bad := range [][]string{nil, {"--"}, {"task-1"}, {"task-1", "echo"}, {"task-1", "--"}} {
		if _, _, err := parseExecArgs(bad); err == nil {
			t.Errorf("parseExecArgs(%v) expected error", bad)
		}
	}
}

func TestParseConsoleArgs(t *testing.T) {
	t.Parallel()

	allowNet, err := parseConsoleArgs(nil)
	if err != nil || allowNet {
		t.Fatalf("parseConsoleArgs(nil) = (%v, %v), want (false, nil)", allowNet, err)
	}

	allowNet, err = parseConsoleArgs([]string{"--allow-net"})
	if err != nil || !allowNet {
		t.Fatalf("parseConsoleArgs(--allow-net) = (%v, %v), want (true, nil)", allowNet, err)
	}

	if _, err := parseConsoleArgs([]string{"extra"}); err == nil {
		t.Fatal("expected error for unexpected console arg")
	}
}

func TestPatchConsoleRunnerContent(t *testing.T) {
	t.Parallel()

	offline, err := patchConsoleRunnerContent(sampleMicrovmRun, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(offline, "-netdev 'user,id=net0,restrict=on'") {
		t.Errorf("expected restrict=on in console runner: %s", offline)
	}

	online, err := patchConsoleRunnerContent(sampleMicrovmRun, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if online != sampleMicrovmRun {
		t.Errorf("expected unchanged runner when allowNet=true")
	}
}

func TestPatchRunnerContent(t *testing.T) {
	t.Parallel()

	t.Run("default is offline with no host workspace mount", func(t *testing.T) {
		t.Parallel()
		got, err := patchRunnerContent(sampleMicrovmRun, patchOptions{
			name:     "dev-1",
			port:     2221,
			stateDir: "/run/user/1000/microvm-sandbox/dev-1",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(got, "-name 'sandbox-dev-1'") {
			t.Errorf("missing patched name: %s", got)
		}
		if !strings.Contains(got, "-append 'systemd.hostname=sandbox-dev-1 console=ttyS0 quiet'") {
			t.Errorf("missing patched hostname in kernel cmdline: %s", got)
		}
		if !strings.Contains(got, "-netdev 'user,id=net0,restrict=on,hostfwd=tcp:127.0.0.1:2221-:22'") {
			t.Errorf("expected restrict=on with hostfwd: %s", got)
		}
		if strings.Contains(got, "mount_tag=workspace") {
			t.Errorf("unexpected workspace mount in default mode: %s", got)
		}
	})

	t.Run("allow-net disables restrict=on", func(t *testing.T) {
		t.Parallel()
		got, err := patchRunnerContent(sampleMicrovmRun, patchOptions{
			name:     "agent-1",
			port:     2222,
			stateDir: "/run/user/1000/microvm-sandbox/agent-1",
			allowNet: true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(got, "restrict=on") {
			t.Errorf("restrict=on must not be present when allowNet is true: %s", got)
		}
		if !strings.Contains(got, "-netdev 'user,id=net0,hostfwd=tcp:127.0.0.1:2222-:22'") {
			t.Errorf("missing hostfwd: %s", got)
		}
	})

	t.Run("mount adds rw workspace share", func(t *testing.T) {
		t.Parallel()
		got, err := patchRunnerContent(sampleMicrovmRun, patchOptions{
			name:     "agent-2",
			port:     2223,
			stateDir: "/run/user/1000/microvm-sandbox/agent-2",
			mountDir: "/home/owner/repos/github.com/kachick/dotfiles/main",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "-fsdev 'local,id=fs_workspace,path=/home/owner/repos/github.com/kachick/dotfiles/main,security_model=none,readonly=false' -device 'virtio-9p-pci,fsdev=fs_workspace,mount_tag=workspace'"
		if !strings.Contains(got, want) {
			t.Errorf("missing workspace share %q in %s", want, got)
		}
	})

	t.Run("mount with readOnly adds ro workspace share", func(t *testing.T) {
		t.Parallel()
		got, err := patchRunnerContent(sampleMicrovmRun, patchOptions{
			name:     "agent-ro",
			port:     2226,
			stateDir: "/run/user/1000/microvm-sandbox/agent-ro",
			mountDir: "/home/owner/repos/github.com/kachick/dotfiles/main",
			readOnly: true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "-fsdev 'local,id=fs_workspace,path=/home/owner/repos/github.com/kachick/dotfiles/main,security_model=none,readonly=true' -device 'virtio-9p-pci,fsdev=fs_workspace,mount_tag=workspace'"
		if !strings.Contains(got, want) {
			t.Errorf("missing read-only workspace share %q in %s", want, got)
		}
	})

	t.Run("rejects unsafe characters in mount path", func(t *testing.T) {
		t.Parallel()
		_, err := patchRunnerContent(sampleMicrovmRun, patchOptions{
			name:     "agent-3",
			port:     2224,
			stateDir: "/run/user/1000/microvm-sandbox/agent-3",
			mountDir: "/tmp/bad,path",
		})
		if err == nil {
			t.Fatal("expected error for comma in mount path")
		}
	})

	t.Run("authDir adds read-only ssh-auth share", func(t *testing.T) {
		t.Parallel()
		got, err := patchRunnerContent(sampleMicrovmRun, patchOptions{
			name:     "auth-1",
			port:     2227,
			stateDir: "/run/user/1000/microvm-sandbox/auth-1",
			authDir:  "/run/user/1000/microvm-sandbox/auth-1/ssh-auth",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "-fsdev 'local,id=fs_ssh_auth,path=/run/user/1000/microvm-sandbox/auth-1/ssh-auth,security_model=none,readonly=true' -device 'virtio-9p-pci,fsdev=fs_ssh_auth,mount_tag=ssh-auth'"
		if !strings.Contains(got, want) {
			t.Errorf("missing ssh-auth share %q in %s", want, got)
		}
	})

	t.Run("rejects unsafe characters in stateDir", func(t *testing.T) {
		t.Parallel()
		_, err := patchRunnerContent(sampleMicrovmRun, patchOptions{
			name:     "agent-4",
			port:     2225,
			stateDir: "/run/user/1000/bad'dir/agent-4",
		})
		if err == nil {
			t.Fatal("expected error for single quote in stateDir")
		}
	})
}

func TestSafeStateDirFor(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for _, bad := range []string{"", ".", "..", "a/b", "../escape"} {
		if _, err := safeStateDirFor(root, bad); err == nil {
			t.Errorf("safeStateDirFor(%q, %q) succeeded, want error", root, bad)
		}
	}
}

func TestValidateMountPath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	got, err := validateMountPath(dir)
	if err != nil {
		t.Fatalf("validateMountPath(%q) unexpected error: %v", dir, err)
	}
	if got != dir {
		t.Errorf("got %q, want %q", got, dir)
	}

	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := validateMountPath(file); err == nil {
		t.Errorf("expected error for non-directory path")
	}
}

func TestRunSubcommands(t *testing.T) {
	t.Parallel()

	t.Run("no args prints usage to stderr and returns error", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		err := run(nil, &stdout, &stderr)
		if err == nil {
			t.Fatal("expected error for missing subcommand")
		}
		if stdout.Len() != 0 {
			t.Errorf("expected empty stdout, got %q", stdout.String())
		}
		if !strings.Contains(stderr.String(), "microvm-sandbox console") {
			t.Errorf("expected usage text in stderr, got %q", stderr.String())
		}
	})

	t.Run("help prints usage to stdout", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		if err := run([]string{"--help"}, &stdout, &stderr); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if stdout.String() != usageText {
			t.Errorf("got stdout %q, want %q", stdout.String(), usageText)
		}
		if stderr.Len() != 0 {
			t.Errorf("expected empty stderr, got %q", stderr.String())
		}
	})

	t.Run("unknown subcommand prints usage to stderr and returns error", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		if err := run([]string{"bogus"}, &stdout, &stderr); err == nil {
			t.Fatal("expected error for unknown subcommand")
		}
		if stderr.String() != usageText {
			t.Errorf("got stderr %q, want %q", stderr.String(), usageText)
		}
	})

	t.Run("down with extra args returns error", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		if err := run([]string{"down", "a", "b"}, &stdout, &stderr); err == nil {
			t.Fatal("expected error for extra down args")
		}
	})
}

func TestProbeSSHBanner(t *testing.T) {
	t.Parallel()

	t.Run("accepts SSH banner", func(t *testing.T) {
		t.Parallel()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("SSH-2.0-OpenSSH_10.6\r\n"))
			_ = conn.Close()
		}()

		if !probeSSHBanner(ln.Addr().String(), time.Second) {
			t.Fatal("expected probeSSHBanner to succeed")
		}
	})

	t.Run("rejects immediate EOF like unready SLiRP port", func(t *testing.T) {
		t.Parallel()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}()

		if probeSSHBanner(ln.Addr().String(), time.Second) {
			t.Fatal("expected probeSSHBanner to fail on immediate EOF")
		}
	})

	t.Run("rejects non-SSH banner", func(t *testing.T) {
		t.Parallel()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\n"))
			_ = conn.Close()
		}()

		if probeSSHBanner(ln.Addr().String(), time.Second) {
			t.Fatal("expected probeSSHBanner to fail on non-SSH response")
		}
	})
}

func TestListRunningInstances(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	pid := os.Getpid()

	runningDir := filepath.Join(root, "alpha")
	if err := os.MkdirAll(runningDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runningDir, "qemu.pid"), []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runningDir, "ssh.port"), []byte("2221\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stoppedDir := filepath.Join(root, "beta")
	if err := os.MkdirAll(stoppedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stoppedDir, "ssh.port"), []byte("2222\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	missingPortDir := filepath.Join(root, "gamma")
	if err := os.MkdirAll(missingPortDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(missingPortDir, "qemu.pid"), []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := listRunningInstances(root)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d running instances, want 1: %+v", len(got), got)
	}
	if got[0].name != "alpha" || got[0].pid != pid || got[0].port != 2221 || !got[0].running {
		t.Errorf("unexpected instance: %+v", got[0])
	}
}

// Why re-exec the test binary instead of writing a temporary shell script?
// Writing an executable file and running it immediately under t.Parallel() hits Linux ETXTBSY
// ("text file busy") when another goroutine forks while the write descriptor is still open
// (https://github.com/golang/go/issues/22315).
func TestPickInstanceWithFzfHelperProcess(t *testing.T) {
	mode := os.Getenv("GO_WANT_FZF_HELPER_PROCESS")
	if mode == "" {
		return
	}
	switch mode {
	case "select-second":
		raw, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(1)
		}
		lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		if len(lines) >= 2 {
			fmt.Println(lines[1])
		}
		os.Exit(0)
	case "cancel":
		os.Exit(130)
	default:
		os.Exit(2)
	}
}

func fakeFzfCommandFactory(mode string) func(args ...string) *exec.Cmd {
	return func(args ...string) *exec.Cmd {
		cmdArgs := append([]string{"-test.run=^TestPickInstanceWithFzfHelperProcess$", "--"}, args...)
		cmd := exec.Command(os.Args[0], cmdArgs...)
		cmd.Env = append(os.Environ(), "GO_WANT_FZF_HELPER_PROCESS="+mode)
		return cmd
	}
}

func TestPickInstanceWithFzf(t *testing.T) {
	t.Parallel()

	t.Run("errors when no instances", func(t *testing.T) {
		t.Parallel()
		if _, err := pickInstanceWithFzf(nil, "ssh> ", "fzf"); err == nil {
			t.Fatal("expected error for empty instances")
		}
	})

	t.Run("returns selected instance name from fzf output", func(t *testing.T) {
		t.Parallel()
		instances := []instanceInfo{
			{name: "alpha", running: true, pid: 1001, port: 2221},
			{name: "work-1", running: false, port: 2222},
		}
		got, err := pickInstanceWithCommand(instances, "down> ", fakeFzfCommandFactory("select-second"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "work-1" {
			t.Errorf("got %q, want %q", got, "work-1")
		}
	})

	t.Run("propagates fzf cancel exit code", func(t *testing.T) {
		t.Parallel()
		instances := []instanceInfo{
			{name: "alpha", running: true, pid: 1001, port: 2221},
		}
		_, err := pickInstanceWithCommand(instances, "exec> ", fakeFzfCommandFactory("cancel"))
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 130 {
			t.Fatalf("got err=%v, want ExitError with code 130", err)
		}
	})
}

func TestSleepHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_SLEEP_HELPER_PROCESS") == "" {
		return
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

func TestWaitForSSHBootTimeoutCleansUpProcessAndStateDir(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	name := "timeout-test"
	stateDir := filepath.Join(root, name)
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "console.log"), []byte("boot line 1\nboot stuck\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestSleepHelperProcess$")
	cmd.Env = append(os.Environ(), "GO_WANT_SLEEP_HELPER_PROCESS=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-waitDone:
		case <-time.After(time.Second):
		}
	})

	pidFile := filepath.Join(stateDir, "qemu.pid")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err := waitForSSHBoot(
		root,
		name,
		stateDir,
		2299,
		2,
		10*time.Millisecond,
		func(string, time.Duration) bool { return false },
		&stdout,
		&stderr,
	)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if !strings.Contains(err.Error(), "timed out waiting for SSH") {
		t.Errorf("unexpected error: %v", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("expected empty stdout on timeout, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "boot stuck") {
		t.Errorf("expected console log tail in stderr, got %q", stderr.String())
	}

	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("helper process is still running after timeout cleanup")
	}

	if _, statErr := os.Stat(stateDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("expected stateDir %q to be removed, stat err=%v", stateDir, statErr)
	}
}

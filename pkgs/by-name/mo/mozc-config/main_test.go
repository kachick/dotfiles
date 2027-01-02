package main

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestBuildCustomKeymapTextproto(t *testing.T) {
	input := "status\tkey\tcommand\nDirectInput\tCtrl Space\tIMEOn\nPrecomposition\tMuhenkan\tIMEOff\n"
	got := string(buildCustomKeymapTextproto([]byte(input)))

	wantPrefix := "session_keymap: CUSTOM\ncustom_keymap_table: \""
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("unexpected prefix:\ngot:  %q\nwant: %q", got, wantPrefix)
	}
	if !strings.Contains(got, `status\tkey\tcommand\n`) {
		t.Fatalf("expected escaped tab and newline in %q", got)
	}
	if !strings.Contains(got, `DirectInput\tCtrl Space\tIMEOn\n`) {
		t.Fatalf("expected Ctrl Space entry in %q", got)
	}
}

func TestResolveProtoDir(t *testing.T) {
	t.Setenv("MOZC_PROTO_DIR", "/env/proto")

	got, err := resolveProtoDir("/flag/proto")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "/flag/proto" {
		t.Fatalf("flag should win over env: got %q, want %q", got, "/flag/proto")
	}

	got, err = resolveProtoDir("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "/env/proto" {
		t.Fatalf("env fallback failed: got %q, want %q", got, "/env/proto")
	}

	t.Setenv("MOZC_PROTO_DIR", "")
	if _, err := resolveProtoDir(""); err == nil {
		t.Fatal("expected error when neither flag nor env is set")
	}
}

func TestDefaultConfigDBPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/custom-xdg")
	got, err := defaultConfigDBPath()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "/tmp/custom-xdg/mozc/config1.db"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSubcommandsReturnFlagErrors(t *testing.T) {
	if err := runDump([]string{"--unknown-flag"}, io.Discard); err == nil {
		t.Error("runDump: expected error for unknown flag, got nil")
	}
	if _, err := runDiff([]string{"--unknown-flag"}, io.Discard); err == nil {
		t.Error("runDiff: expected error for unknown flag, got nil")
	}
	if err := runEncode([]string{"--unknown-flag"}, io.Discard); err == nil {
		t.Error("runEncode: expected error for unknown flag, got nil")
	}
	if err := runReload([]string{"--unknown-flag"}); err == nil {
		t.Error("runReload: expected error for unknown flag, got nil")
	}
}

func writeFakeIBus(t *testing.T, dir, addressOutput string, restartExitCode int) string {
	t.Helper()
	logFile := filepath.Join(dir, "ibus.log")
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> \"" + logFile + "\"\n" +
		"case \"$1\" in\n" +
		"  address)\n" +
		"    printf '%s\\n' '" + addressOutput + "'\n" +
		"    exit 0\n" +
		"    ;;\n" +
		"  write-cache)\n" +
		"    exit 0\n" +
		"    ;;\n" +
		"  restart)\n" +
		"    exit " + strconv.Itoa(restartExitCode) + "\n" +
		"    ;;\n" +
		"  *)\n" +
		"    exit 1\n" +
		"    ;;\n" +
		"esac\n"
	path := filepath.Join(dir, "ibus")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("writing fake ibus: %v", err)
	}
	return logFile
}

func writeFakePgrep(t *testing.T, dir string, exitCode int) {
	t.Helper()
	script := "#!/bin/sh\nexit " + strconv.Itoa(exitCode) + "\n"
	path := filepath.Join(dir, "pgrep")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("writing fake pgrep: %v", err)
	}
}

func writeFakePkill(t *testing.T, dir string) string {
	t.Helper()
	logFile := filepath.Join(dir, "pkill.log")
	script := "#!/bin/sh\necho \"$*\" >> \"" + logFile + "\"\nexit 1\n"
	path := filepath.Join(dir, "pkill")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("writing fake pkill: %v", err)
	}
	return logFile
}

func TestRunReloadIfRunningSkipsWhenNoSessionOrNullAddress(t *testing.T) {
	tests := []struct {
		name          string
		xdgRuntimeDir string
		addressOutput string
		pgrepExitCode int
	}{
		{
			name:          "null address without XDG_RUNTIME_DIR",
			xdgRuntimeDir: "",
			addressOutput: "(null)",
			pgrepExitCode: 1,
		},
		{
			name:          "null address with XDG_RUNTIME_DIR",
			xdgRuntimeDir: "/run/user/1000",
			addressOutput: "(null)",
			pgrepExitCode: 0,
		},
		{
			name:          "empty address with XDG_RUNTIME_DIR",
			xdgRuntimeDir: "/run/user/1000",
			addressOutput: "",
			pgrepExitCode: 0,
		},
		{
			name:          "valid address without XDG_RUNTIME_DIR",
			xdgRuntimeDir: "",
			addressOutput: "unix:path=/run/user/1000/ibus-test,guid=1234",
			pgrepExitCode: 0,
		},
		{
			name:          "stale bus address without running ibus-daemon",
			xdgRuntimeDir: "/run/user/1000",
			addressOutput: "unix:path=/run/user/1000/ibus-stale,guid=1234",
			pgrepExitCode: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			logFile := writeFakeIBus(t, binDir, tc.addressOutput, 1)
			writeFakePgrep(t, binDir, tc.pgrepExitCode)
			pkillLog := writeFakePkill(t, binDir)
			t.Setenv("PATH", binDir)
			t.Setenv("XDG_RUNTIME_DIR", tc.xdgRuntimeDir)

			if err := runReload([]string{"--if-running"}); err != nil {
				t.Fatalf("expected nil when IBus is not running, got: %v", err)
			}

			raw, err := os.ReadFile(logFile)
			if err != nil && !os.IsNotExist(err) {
				t.Fatalf("reading log: %v", err)
			}
			if strings.Contains(string(raw), "restart") {
				t.Fatalf("expected ibus restart to be skipped, log:\n%s", string(raw))
			}

			pkillRaw, err := os.ReadFile(pkillLog)
			if err != nil {
				t.Fatalf("expected pkill to run for mozc_server even when IBus is skipped: %v", err)
			}
			if !strings.Contains(string(pkillRaw), "mozc_server") {
				t.Fatalf("expected mozc_server in pkill args, got:\n%s", string(pkillRaw))
			}
		})
	}
}

func TestRunReloadIfRunningExecutesWhenAddressValid(t *testing.T) {
	binDir := t.TempDir()
	logFile := writeFakeIBus(t, binDir, "unix:path=/run/user/1000/ibus-test,guid=1234", 0)
	writeFakePgrep(t, binDir, 0)
	t.Setenv("PATH", binDir)
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")

	if err := runReload([]string{"--if-running"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("reading log: %v", err)
	}
	got := string(raw)
	for _, want := range []string{"address", "write-cache", "restart"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in ibus calls, got:\n%s", want, got)
		}
	}
}

func TestRunReloadDoesNotHangWhenIBusRestartLeavesBackgroundChild(t *testing.T) {
	origDelay := reloadWaitDelay
	reloadWaitDelay = 100 * time.Millisecond
	t.Cleanup(func() {
		reloadWaitDelay = origDelay
	})

	binDir := t.TempDir()
	// Simulate `ibus restart` spawning a daemon child that inherits stderr.
	script := "#!/bin/sh\n" +
		"case \"$1\" in\n" +
		"  write-cache) exit 0 ;;\n" +
		"  restart) sleep 2 </dev/null >/dev/null & exit 0 ;;\n" +
		"  *) exit 1 ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(binDir, "ibus"), []byte(script), 0o755); err != nil {
		t.Fatalf("writing fake ibus: %v", err)
	}
	writeFakePkill(t, binDir)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	done := make(chan error, 1)
	go func() {
		done <- runReload(nil)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected reload to succeed even with lingering child stderr, got: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runReload hung waiting for background child spawned by ibus restart")
	}
}

func TestRunReloadWithoutIfRunningReturnsErrorOnFailure(t *testing.T) {
	binDir := t.TempDir()
	writeFakeIBus(t, binDir, "(null)", 1)
	t.Setenv("PATH", binDir)
	t.Setenv("XDG_RUNTIME_DIR", "")

	if err := runReload(nil); err == nil {
		t.Fatal("expected error when ibus restart fails without --if-running")
	}
}

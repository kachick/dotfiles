package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRunCheckSampleNixos(t *testing.T) {
	t.Run("patches sample flake to local path and runs nix dry-run", func(t *testing.T) {
		repoRoot := t.TempDir()
		sampleDir := filepath.Join(repoRoot, "nixos", "hosts", "sample")
		if err := os.MkdirAll(sampleDir, 0o755); err != nil {
			t.Fatal(err)
		}
		sampleFlake := `{ inputs.dotfiles.url = "github:kachick/dotfiles"; }`
		if err := os.WriteFile(filepath.Join(sampleDir, "flake.nix"), []byte(sampleFlake), 0o644); err != nil {
			t.Fatal(err)
		}

		var calls []recordedCall
		var stdout bytes.Buffer
		var inspectedFlake string
		var hasHardwareConfig bool

		e := testEnv(&calls)
		e.stdout = &stdout
		e.getwd = func() (string, error) { return repoRoot, nil }
		e.runCmdInDir = func(dir, name string, args ...string) error {
			data, err := os.ReadFile(filepath.Join(dir, "flake.nix"))
			if err != nil {
				t.Fatalf("reading patched flake.nix: %v", err)
			}
			inspectedFlake = string(data)
			if _, err := os.Stat(filepath.Join(dir, "hardware-configuration.nix")); err == nil {
				hasHardwareConfig = true
			}
			calls = append(calls, recordedCall{name: name, args: args})
			return nil
		}

		if err := run([]string{"check-sample-nixos"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if !strings.Contains(inspectedFlake, "path:"+repoRoot) || strings.Contains(inspectedFlake, "github:kachick/dotfiles") {
			t.Fatalf("patched flake.nix = %q, expected local path replacement", inspectedFlake)
		}
		if !hasHardwareConfig {
			t.Fatal("expected hardware-configuration.nix to be created")
		}
		want := []recordedCall{{
			name: "nix",
			args: []string{"build", ".#nixosConfigurations.sample.config.system.build.toplevel", "--dry-run", "--show-trace"},
		}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})

	t.Run("rejects unexpected arguments", func(t *testing.T) {
		var calls []recordedCall
		if err := run([]string{"check-sample-nixos", "extra"}, testEnv(&calls)); err == nil {
			t.Fatal("expected error for extra argument, got nil")
		}
	})
}

func TestRunNixosISO(t *testing.T) {
	t.Run("builds ISO, copies to destination, syncs, and deletes store path", func(t *testing.T) {
		destDir := t.TempDir()
		isoOutDir := t.TempDir()
		isoSubDir := filepath.Join(isoOutDir, "iso")
		if err := os.MkdirAll(isoSubDir, 0o755); err != nil {
			t.Fatal(err)
		}
		isoFile := filepath.Join(isoSubDir, "nixos-installer.iso")
		if err := os.WriteFile(isoFile, []byte("iso"), 0o644); err != nil {
			t.Fatal(err)
		}

		var calls []recordedCall
		var stdout bytes.Buffer
		clock := time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)

		e := testEnv(&calls)
		e.stdout = &stdout
		e.now = func() time.Time { return clock }
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			calls = append(calls, recordedCall{name: name, args: args})
			clock = clock.Add(12*time.Second + 340*time.Millisecond)
			return []byte(isoOutDir + "\n"), nil
		}
		e.runCmd = func(name string, args ...string) error {
			calls = append(calls, recordedCall{name: name, args: args})
			switch name {
			case "cp":
				clock = clock.Add(1200 * time.Millisecond)
			case "sync":
				clock = clock.Add(26*time.Second + 500*time.Millisecond)
			case "nix":
				clock = clock.Add(400 * time.Millisecond)
			}
			return nil
		}

		if err := run([]string{"nixos-iso", destDir}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := []recordedCall{
			{
				name: "nix",
				args: []string{"build", ".#nixosConfigurations.installer.config.system.build.isoImage", "--no-link", "--print-out-paths", "--show-trace"},
			},
			{
				name: "cp",
				args: []string{"--verbose", isoFile, destDir + string(filepath.Separator)},
			},
			{
				name: "sync",
				args: []string{"--file-system", destDir},
			},
			{
				name: "nix",
				args: []string{"store", "delete", isoOutDir},
			},
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}

		wantOutput := strings.Join([]string{
			"[1/4] Building installer ISO...",
			"[1/4] Done (12.3s)",
			"[2/4] Copying ISO (3 B) to " + destDir + "...",
			"[2/4] Done (1.2s)",
			"[3/4] Syncing destination filesystem...",
			"[3/4] Done (26.5s)",
			"[4/4] Deleting ISO store path...",
			"[4/4] Done (400ms)",
			"Total: 40.4s",
			"",
		}, "\n")
		if stdout.String() != wantOutput {
			t.Fatalf("stdout =\n%s\nwant:\n%s", stdout.String(), wantOutput)
		}
	})

	t.Run("fails before building when destination directory is missing", func(t *testing.T) {
		var calls []recordedCall
		e := testEnv(&calls)
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			t.Fatal("nix build should not be called when destination is missing")
			return nil, nil
		}

		missing := filepath.Join(t.TempDir(), "does-not-exist")
		if err := run([]string{"nixos-iso", missing}, e); err == nil {
			t.Fatal("expected error for missing destination directory, got nil")
		}
	})

	t.Run("rejects too many arguments", func(t *testing.T) {
		var calls []recordedCall
		if err := run([]string{"nixos-iso", "/a", "/b"}, testEnv(&calls)); err == nil {
			t.Fatal("expected error for too many arguments, got nil")
		}
	})
}

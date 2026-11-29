package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRunContainerBuild(t *testing.T) {
	t.Run("skips podman load when cached stream path and image ID match", func(t *testing.T) {
		cacheRoot := t.TempDir()
		statePath := filepath.Join(cacheRoot, "dotfiles", "container-build-state")
		if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(statePath, []byte("/nix/store/abc-stream img-123\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		var calls []recordedCall
		var stdout bytes.Buffer
		e := testEnv(&calls)
		e.stdout = &stdout
		e.cacheDir = func() (string, error) { return cacheRoot, nil }
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			if name == "nix" {
				return []byte("/nix/store/abc-stream\n"), nil
			}
			if name == "podman" && len(args) >= 2 && args[1] == "inspect" {
				return []byte("img-123\n"), nil
			}
			return nil, errors.New("unexpected command")
		}
		e.cmdExitOK = func(name string, args ...string) (bool, error) {
			return true, nil
		}
		e.runPipe = func(srcName string, srcArgs []string, dstName string, dstArgs []string) error {
			t.Fatal("runPipe should not be called when cache matches")
			return nil
		}

		if err := run([]string{"container-build"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(stdout.String(), "already up to date") {
			t.Fatalf("expected skip message, got %q", stdout.String())
		}
	})

	t.Run("streams image and writes cache when forced", func(t *testing.T) {
		cacheRoot := t.TempDir()
		var calls []recordedCall
		var piped []string
		e := testEnv(&calls)
		e.cacheDir = func() (string, error) { return cacheRoot, nil }
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			if name == "nix" {
				return []byte("/nix/store/new-stream\n"), nil
			}
			if name == "podman" && len(args) >= 2 && args[1] == "inspect" {
				return []byte("img-456\n"), nil
			}
			return nil, errors.New("unexpected command")
		}
		e.runPipe = func(srcName string, srcArgs []string, dstName string, dstArgs []string) error {
			piped = append(piped, srcName+" | "+dstName+" "+strings.Join(dstArgs, " "))
			return nil
		}

		if err := run([]string{"container-build", "--force"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		wantPiped := []string{"/nix/store/new-stream | podman load"}
		if !reflect.DeepEqual(piped, wantPiped) {
			t.Fatalf("piped = %v, want %v", piped, wantPiped)
		}

		stateData, err := os.ReadFile(filepath.Join(cacheRoot, "dotfiles", "container-build-state"))
		if err != nil {
			t.Fatalf("reading cache state: %v", err)
		}
		if got, want := string(stateData), "/nix/store/new-stream img-456\n"; got != want {
			t.Fatalf("state = %q, want %q", got, want)
		}
	})

	t.Run("rejects unknown option", func(t *testing.T) {
		var calls []recordedCall
		if err := run([]string{"container-build", "--bogus"}, testEnv(&calls)); err == nil {
			t.Fatal("expected error for unknown option, got nil")
		}
	})
}

func TestParseContainerTestArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    containerTestOptions
		wantErr bool
	}{
		{
			name: "defaults to local image",
			args: nil,
			want: containerTestOptions{mode: "local", image: "localhost/home:latest"},
		},
		{
			name: "ghcr tag",
			args: []string{"--ghcr", "20261129-utc"},
			want: containerTestOptions{mode: "ghcr", image: "ghcr.io/kachick/home:20261129-utc"},
		},
		{
			name: "explicit image",
			args: []string{"--image", "home:ref"},
			want: containerTestOptions{mode: "image", image: "home:ref"},
		},
		{
			name: "local with custom image",
			args: []string{"--local", "localhost/custom:dev"},
			want: containerTestOptions{mode: "local", image: "localhost/custom:dev"},
		},
		{
			name:    "missing image argument",
			args:    []string{"--image"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseContainerTestArgs(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRunContainerTest(t *testing.T) {
	t.Run("runs all smoke checks and kills container on exit", func(t *testing.T) {
		repoRoot := t.TempDir()
		var killedID string
		var calls []recordedCall
		var stdout bytes.Buffer
		e := testEnv(&calls)
		e.stdout = &stdout
		e.getwd = func() (string, error) { return repoRoot, nil }
		e.sleep = func(time.Duration) {}
		e.cmdExitOK = func(name string, args ...string) (bool, error) {
			return true, nil
		}
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			if name == "podman" && len(args) > 0 && args[0] == "run" {
				return []byte("cid-123\n"), nil
			}
			if name == "podman" && len(args) > 0 && args[0] == "exec" {
				return []byte("LANG=ja_JP.UTF-8\n"), nil
			}
			return nil, errors.New("unexpected cmdOutput")
		}
		e.cmdCombinedOutput = func(name string, args ...string) ([]byte, error) {
			if name == "podman" && len(args) >= 2 && args[0] == "kill" {
				killedID = args[1]
				return nil, nil
			}
			if name == "podman" && len(args) > 0 && args[0] == "exec" {
				return []byte("Trusted: 1\n"), nil
			}
			if name == "nix" {
				return []byte("Run 'task container:build' first."), errors.New("exit status 1")
			}
			return nil, errors.New("unexpected cmdCombinedOutput")
		}
		e.cmdCombinedOutputWithStdin = func(stdin, name string, args ...string) ([]byte, error) {
			if stdin != "exit\n" {
				t.Fatalf("unexpected stdin %q", stdin)
			}
			return []byte("ok\n"), nil
		}

		if err := run([]string{"container-test", "--local"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if killedID != "cid-123" {
			t.Fatalf("killedID = %q, want %q", killedID, "cid-123")
		}
		if !strings.Contains(stdout.String(), "All container smoke tests passed!") {
			t.Fatalf("missing pass summary in output:\n%s", stdout.String())
		}
	})

	t.Run("fails when setlocale warning is present", func(t *testing.T) {
		var calls []recordedCall
		e := testEnv(&calls)
		e.getwd = func() (string, error) { return t.TempDir(), nil }
		e.sleep = func(time.Duration) {}
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			return []byte("cid-456\n"), nil
		}
		e.cmdCombinedOutput = func(name string, args ...string) ([]byte, error) {
			return nil, nil
		}
		e.cmdCombinedOutputWithStdin = func(stdin, name string, args ...string) ([]byte, error) {
			return []byte("bash: warning: setlocale: LC_ALL: cannot change locale (ja_JP.UTF-8)"), nil
		}

		err := run([]string{"container-test", "--image", "home:test"}, e)
		if err == nil || !strings.Contains(err.Error(), "setlocale warning") {
			t.Fatalf("expected setlocale error, got %v", err)
		}
	})
}

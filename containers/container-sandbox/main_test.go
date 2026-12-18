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

type recordedCall struct {
	kind string
	name string
	args []string
}

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    options
		wantErr string
	}{
		{
			name: "default local",
			args: nil,
			want: options{mode: modeLocal},
		},
		{
			name: "local with image",
			args: []string{"--local", "localhost/custom:tag"},
			want: options{mode: modeLocal, image: "localhost/custom:tag"},
		},
		{
			name: "local followed by live and allow-net",
			args: []string{"--local", "--live", "--allow-net"},
			want: options{mode: modeLocal, live: true, allowNet: true},
		},
		{
			name: "ghcr with tag",
			args: []string{"--ghcr", "abc123"},
			want: options{mode: modeGHCR, image: "abc123"},
		},
		{
			name: "image with command",
			args: []string{"--image", "home:test", "--", "bash", "-lc", "la"},
			want: options{mode: modeImage, image: "home:test", cmd: []string{"bash", "-lc", "la"}},
		},
		{
			name: "help",
			args: []string{"--help"},
			want: options{mode: modeLocal, showHelp: true},
		},
		{
			name:    "ghcr missing tag",
			args:    []string{"--ghcr"},
			wantErr: "Error: --ghcr requires a tag argument",
		},
		{
			name:    "image missing argument",
			args:    []string{"--image"},
			wantErr: "Error: --image requires an image argument",
		},
		{
			name:    "unknown option",
			args:    []string{"--bogus"},
			wantErr: "Error: Unknown option '--bogus'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseArgs(tt.args)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("parseArgs(%v) err = %v, want %q", tt.args, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseArgs(%v) unexpected error: %v", tt.args, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("parseArgs(%v) = %+v, want %+v", tt.args, got, tt.want)
			}
		})
	}
}

func TestRunMissingLocalImage(t *testing.T) {
	var calls []recordedCall
	var stdout, stderr bytes.Buffer

	r := &runner{
		stdout: &stdout,
		stderr: &stderr,
		isTTY:  func() bool { return false },
		getenv: func(string) string { return "" },
		sleep:  func(time.Duration) {},
		runQuiet: func(name string, args ...string) error {
			calls = append(calls, recordedCall{kind: "quiet", name: name, args: args})
			return errors.New("image not found")
		},
	}

	err := r.run([]string{"--local", "localhost/nonexistent:latest"})
	var exitErr *exitError
	if !errors.As(err, &exitErr) || exitErr.code != 1 {
		t.Fatalf("err = %v, want exit code 1", err)
	}
	if !strings.Contains(stderr.String(), "task container:build") {
		t.Fatalf("stderr = %q, want missing image guidance", stderr.String())
	}
	wantCalls := []recordedCall{
		{kind: "quiet", name: "podman", args: []string{"image", "exists", "localhost/nonexistent:latest"}},
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %+v, want %+v", calls, wantCalls)
	}
}

func TestRunGHCRAndCleanupOnExecError(t *testing.T) {
	var calls []recordedCall
	var stdout, stderr bytes.Buffer

	r := &runner{
		stdout: &stdout,
		stderr: &stderr,
		isTTY:  func() bool { return true },
		getenv: func(k string) string {
			if k == "TERM" {
				return "xterm-256color"
			}
			return ""
		},
		sleep: func(time.Duration) {},
		runCapture: func(name string, args ...string) (string, error) {
			calls = append(calls, recordedCall{kind: "capture", name: name, args: args})
			if len(args) > 0 && args[0] == "pull" {
				return "ghcr.io/kachick/home:sha123", nil
			}
			return "cid-42", nil
		},
		runQuiet: func(name string, args ...string) error {
			calls = append(calls, recordedCall{kind: "quiet", name: name, args: args})
			return nil
		},
		runAttach: func(name string, args ...string) error {
			calls = append(calls, recordedCall{kind: "attach", name: name, args: args})
			return errors.New("shell failed")
		},
	}

	err := r.run([]string{"--ghcr", "sha123"})
	if err == nil {
		t.Fatal("expected error from exec failure")
	}
	if !strings.Contains(stdout.String(), "podman login ghcr.io") {
		t.Fatalf("stdout missing GHCR guidance: %q", stdout.String())
	}

	wantCalls := []recordedCall{
		{kind: "capture", name: "podman", args: []string{"pull", "ghcr.io/kachick/home:sha123"}},
		{kind: "capture", name: "podman", args: []string{"run", "--detach", "--rm", "--network=none", "ghcr.io/kachick/home:sha123"}},
		{
			kind: "attach",
			name: "podman",
			args: []string{
				"exec",
				"--user=visitor",
				"--workdir=/home/visitor",
				"--env=TERM=xterm-256color",
				"--interactive",
				"--tty",
				"cid-42",
				"/home/visitor/.nix-profile/bin/bash",
				"--login",
			},
		},
		{kind: "quiet", name: "podman", args: []string{"kill", "cid-42"}},
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %+v, want %+v", calls, wantCalls)
	}
}

func TestRunLiveMountsAndMasksSecretsRecursively(t *testing.T) {
	tmpDir := t.TempDir()
	mustWrite := func(rel string) {
		t.Helper()
		full := filepath.Join(tmpDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("SECRET=1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(".env")
	mustWrite(".env.example")
	mustWrite("sub/.env.local")
	mustWrite("sub/tls.key")
	mustWrite(".git/.env")

	var calls []recordedCall
	var stdout, stderr bytes.Buffer

	r := &runner{
		stdout: &stdout,
		stderr: &stderr,
		isTTY:  func() bool { return false },
		getenv: func(string) string { return "" },
		getwd:  func() (string, error) { return tmpDir, nil },
		sleep:  func(time.Duration) {},
		runCapture: func(name string, args ...string) (string, error) {
			calls = append(calls, recordedCall{kind: "capture", name: name, args: args})
			if name == "git" {
				return tmpDir, nil
			}
			return "cid-live", nil
		},
		runQuiet: func(name string, args ...string) error {
			calls = append(calls, recordedCall{kind: "quiet", name: name, args: args})
			return nil
		},
		runAttach: func(name string, args ...string) error {
			calls = append(calls, recordedCall{kind: "attach", name: name, args: args})
			return nil
		},
	}

	if err := r.run([]string{"--image", "home:dev", "--live", "--allow-net", "--", "echo", "ok"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(stdout.String(), "Live mount enabled:") {
		t.Fatalf("stdout missing live mount message: %q", stdout.String())
	}

	wantCalls := []recordedCall{
		{kind: "capture", name: "git", args: []string{"rev-parse", "--show-toplevel"}},
		{
			kind: "capture",
			name: "podman",
			args: []string{
				"run", "--detach", "--rm",
				"--volume", tmpDir + ":/workspace/dotfiles:ro",
				"--volume", "/dev/null:/workspace/dotfiles/.env:ro",
				"--volume", "/dev/null:/workspace/dotfiles/sub/.env.local:ro",
				"--volume", "/dev/null:/workspace/dotfiles/sub/tls.key:ro",
				"home:dev",
			},
		},
		{
			kind: "attach",
			name: "podman",
			args: []string{
				"exec",
				"--user=visitor",
				"--workdir=/home/visitor",
				"--env=TERM=xterm",
				"--interactive",
				"cid-live",
				"echo",
				"ok",
			},
		},
		{kind: "quiet", name: "podman", args: []string{"kill", "cid-live"}},
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %+v, want %+v", calls, wantCalls)
	}
}

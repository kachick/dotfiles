package main

import (
	"fmt"
	"reflect"
	"testing"
)

type stubExitError int

func (c stubExitError) Error() string { return fmt.Sprintf("exit status %d", int(c)) }
func (c stubExitError) ExitCode() int { return int(c) }

func TestRunDiff(t *testing.T) {
	t.Run("compares NixOS current system against built toplevel and accepts exit code 1", func(t *testing.T) {
		var calls []recordedCall
		e := testEnv(&calls)
		e.fileExists = func(path string) bool {
			return path == nixosMarkerPath || path == nixosCurrentSystemPath
		}
		baseOut := e.cmdOutput
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			if name == "iets" && len(args) == 4 && args[0] == "build" {
				return []byte("/nix/store/new-nixos-system\n"), nil
			}
			return baseOut(name, args...)
		}
		e.runCmd = func(name string, args ...string) error {
			calls = append(calls, recordedCall{name: name, args: args})
			return stubExitError(1)
		}

		if err := run([]string{"diff"}, e); err != nil {
			t.Fatalf("expected exit code 1 (differences found) to succeed, got: %v", err)
		}

		want := []recordedCall{{
			name: "iets",
			args: []string{"diff", "--closure", nixosCurrentSystemPath, "/nix/store/new-nixos-system"},
		}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})

	t.Run("fails when iets diff returns exit code 2", func(t *testing.T) {
		var calls []recordedCall
		e := testEnv(&calls)
		e.runCmd = func(name string, args ...string) error {
			calls = append(calls, recordedCall{name: name, args: args})
			return stubExitError(2)
		}

		if err := run([]string{"diff", ".#packages.x86_64-linux.a", ".#packages.x86_64-linux.b"}, e); err == nil {
			t.Fatal("expected error for iets diff exit code 2, got nil")
		}
	})

	t.Run("compares Home Manager profile against built activationPackage", func(t *testing.T) {
		var calls []recordedCall
		e := testEnv(&calls)
		e.hostname = func() (string, error) { return "lima", nil }
		e.getenv = func(key string) string {
			switch key {
			case "USER":
				return "visitor"
			case "HOME":
				return "/home/visitor"
			default:
				return ""
			}
		}
		profile := "/home/visitor/.local/state/nix/profiles/home-manager"
		e.fileExists = func(path string) bool { return path == profile }
		baseOut := e.cmdOutput
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			if name == "iets" && len(args) == 4 && args[0] == "build" {
				return []byte("/nix/store/new-hm-activation\n"), nil
			}
			return baseOut(name, args...)
		}

		if err := run([]string{"diff"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := []recordedCall{{
			name: "iets",
			args: []string{"diff", "--closure", profile, "/nix/store/new-hm-activation"},
		}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})

	t.Run("passes two explicit targets and --closure flag to iets diff", func(t *testing.T) {
		var calls []recordedCall
		e := testEnv(&calls)

		if err := run([]string{"diff", "--closure", "/nix/store/old", "/nix/store/new"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := []recordedCall{{
			name: "iets",
			args: []string{"diff", "--closure", "/nix/store/old", "/nix/store/new"},
		}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})

	t.Run("apply dry-run on NixOS runs iets diff --closure when current system and result exist", func(t *testing.T) {
		var calls []recordedCall
		e := testEnv(&calls)
		e.fileExists = func(path string) bool {
			return path == nixosMarkerPath || path == nixosCurrentSystemPath || path == "result"
		}
		e.runCmd = func(name string, args ...string) error {
			calls = append(calls, recordedCall{name: name, args: args})
			if name == "iets" {
				return stubExitError(1)
			}
			return nil
		}

		if err := run([]string{"apply", "--dry-run"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := []recordedCall{
			{
				name: "nixos-rebuild",
				args: []string{"build", "--flake", ".#laptop", "--show-trace"},
			},
			{
				name: "iets",
				args: []string{"diff", "--closure", nixosCurrentSystemPath, "result"},
			},
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})
}

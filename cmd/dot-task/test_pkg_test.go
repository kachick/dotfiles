package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRunTestPkg(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"pkgs/by-name/un/unlock-ssh-keys/main.go",
		"pkgs/by-name/gi/git-x/main.go",
		"pkgs/by-name/ir/ir/ir.bash",
	} {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("stub\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("lists only Go packages under pkgs/by-name", func(t *testing.T) {
		var stdout bytes.Buffer
		e := env{
			stdout: &stdout,
			getwd:  func() (string, error) { return root, nil },
		}
		if err := run([]string{"test-pkg", "--list"}, e); err != nil {
			t.Fatalf("run test-pkg --list failed: %v", err)
		}
		got := strings.Fields(stdout.String())
		want := []string{"git-x", "unlock-ssh-keys"}
		if !slices.Equal(got, want) {
			t.Errorf("listed packages = %v, want %v", got, want)
		}
	})

	t.Run("uses package derivation when no passthru.tests.integration exists", func(t *testing.T) {
		var gotCmd string
		var gotArgs []string
		e := env{
			getwd: func() (string, error) { return root, nil },
			cmdExitOK: func(name string, args ...string) (bool, error) {
				return false, nil
			},
			runCmd: func(name string, args ...string) error {
				gotCmd = name
				gotArgs = args
				return nil
			},
		}

		if err := run([]string{"test-pkg", "unlock-ssh-keys", "-v"}, e); err != nil {
			t.Fatalf("run test-pkg failed: %v", err)
		}
		wantArgs := []string{
			"develop",
			"--no-update-lock-file",
			".#unlock-ssh-keys",
			"--command",
			"go",
			"test",
			"-tags=integration",
			"./pkgs/by-name/un/unlock-ssh-keys/...",
			"-v",
		}
		if gotCmd != "nix" || !slices.Equal(gotArgs, wantArgs) {
			t.Errorf("cmd = %s %v, want nix %v", gotCmd, gotArgs, wantArgs)
		}
	})

	t.Run("prefers passthru.tests.integration when present", func(t *testing.T) {
		var gotArgs []string
		e := env{
			getwd: func() (string, error) { return root, nil },
			cmdExitOK: func(name string, args ...string) (bool, error) {
				return slices.Contains(args, ".#git-x.passthru.tests.integration.drvPath"), nil
			},
			runCmd: func(name string, args ...string) error {
				gotArgs = args
				return nil
			},
		}

		if err := run([]string{"test-pkg", "git-x"}, e); err != nil {
			t.Fatalf("run test-pkg git-x failed: %v", err)
		}
		if !slices.Contains(gotArgs, ".#git-x.passthru.tests.integration") {
			t.Errorf("expected passthru.tests.integration target in %v", gotArgs)
		}
	})

	t.Run("rejects non-Go package", func(t *testing.T) {
		e := env{
			getwd: func() (string, error) { return root, nil },
		}
		if err := run([]string{"test-pkg", "ir"}, e); err == nil {
			t.Fatal("expected error for non-Go package, got nil")
		}
	})
}

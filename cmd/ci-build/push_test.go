package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPinEvaluatedFlakeAttr(t *testing.T) {
	t.Run("skips pinning when evaluated store path does not exist", func(t *testing.T) {
		missingPath := filepath.Join(t.TempDir(), "not-built")
		called := false
		err := pinEvaluatedFlakeAttr(
			"dotfiles-main-nixos",
			".#nixosConfigurations.desktop-free.config.system.build.toplevel",
			func(string) (string, error) { return missingPath, nil },
			os.Stat,
			func(string, string) error {
				called = true
				return nil
			},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if called {
			t.Fatal("pinFn should not be called when store path is missing")
		}
	})

	t.Run("pins when evaluated store path exists", func(t *testing.T) {
		existingPath := filepath.Join(t.TempDir(), "built")
		if err := os.WriteFile(existingPath, []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
		var gotName, gotPath string
		err := pinEvaluatedFlakeAttr(
			"dotfiles-main-nixos",
			".#nixosConfigurations.desktop-free.config.system.build.toplevel",
			func(string) (string, error) { return existingPath, nil },
			os.Stat,
			func(name, path string) error {
				gotName = name
				gotPath = path
				return nil
			},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotName != "dotfiles-main-nixos" || gotPath != existingPath {
			t.Fatalf("pinFn called with (%q, %q), want (%q, %q)", gotName, gotPath, "dotfiles-main-nixos", existingPath)
		}
	})
}

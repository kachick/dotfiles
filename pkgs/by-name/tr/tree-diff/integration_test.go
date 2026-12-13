//go:build integration

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunTreeDiff(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()

	for _, d := range []string{dirA, dirB} {
		if err := os.MkdirAll(filepath.Join(d, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "a.txt"), []byte("a"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "sub", "item.txt"), []byte("i"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("identical directories", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{dirA, dirB}, nil, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Fatalf("expected empty diff output, got:\n%s", stdout.String())
		}
	})

	t.Run("added file at end keeps previous lines intact", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dirB, "z.txt"), []byte("z"), 0o644); err != nil {
			t.Fatal(err)
		}

		var stdout, stderr bytes.Buffer
		code := run([]string{dirA, dirB}, nil, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1; stderr: %s", code, stderr.String())
		}

		diffOut := stdout.String()
		if !strings.Contains(diffOut, "+├── z.txt") {
			t.Fatalf("expected diff to contain '+├── z.txt', got:\n%s", diffOut)
		}
		if strings.Contains(diffOut, "-├── ") {
			t.Fatalf("expected no removed sibling lines when adding z.txt, got:\n%s", diffOut)
		}
	})

	t.Run("hidden flag includes dotfile diff", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dirB, ".env"), []byte("K=V"), 0o644); err != nil {
			t.Fatal(err)
		}

		var stdout, stderr bytes.Buffer
		code := run([]string{"--all", dirA, dirB}, nil, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1; stderr: %s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "+├── .env") {
			t.Fatalf("expected diff to contain '+├── .env', got:\n%s", stdout.String())
		}
	})
}

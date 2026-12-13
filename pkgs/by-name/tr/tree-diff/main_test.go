package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderNormalizedTree(t *testing.T) {
	root := t.TempDir()

	if err := os.MkdirAll(filepath.Join(root, "sub", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".hidden"), []byte("h"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "b.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "nested", "c.txt"), []byte("c"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlink to a directory must not recurse.
	if err := os.Symlink(filepath.Join(root, "sub"), filepath.Join(root, "link_to_sub")); err != nil {
		t.Fatal(err)
	}

	got, err := renderNormalizedTree(root, false)
	if err != nil {
		t.Fatalf("renderNormalizedTree failed: %v", err)
	}

	want := strings.Join([]string{
		".",
		"├── a.txt",
		"├── link_to_sub -> " + filepath.Join(root, "sub"),
		"├── sub/",
		"│   ├── b.txt",
		"│   ├── nested/",
		"│   │   ├── c.txt",
		"",
	}, "\n")

	if got != want {
		t.Fatalf("rendered tree mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "└── ") {
		t.Fatalf("output must never contain corner connector '└── ':\n%s", got)
	}
}

func TestRenderNormalizedTree_HiddenFlag(t *testing.T) {
	root := t.TempDir()

	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("dist/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".hidden_dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".hidden_dir", "secret.txt"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "visible.txt"), []byte("v"), 0o644); err != nil {
		t.Fatal(err)
	}

	withoutHidden, err := renderNormalizedTree(root, false)
	if err != nil {
		t.Fatalf("renderNormalizedTree(false) failed: %v", err)
	}
	if strings.Contains(withoutHidden, ".gitignore") || strings.Contains(withoutHidden, ".hidden_dir") {
		t.Fatalf("expected hidden entries to be excluded by default:\n%s", withoutHidden)
	}

	withHidden, err := renderNormalizedTree(root, true)
	if err != nil {
		t.Fatalf("renderNormalizedTree(true) failed: %v", err)
	}
	want := strings.Join([]string{
		".",
		"├── .gitignore",
		"├── .hidden_dir/",
		"│   ├── secret.txt",
		"├── visible.txt",
		"",
	}, "\n")
	if withHidden != want {
		t.Fatalf("rendered tree with hidden entries mismatch:\ngot:\n%s\nwant:\n%s", withHidden, want)
	}
}

func TestRunTreeDiffInvalidArgs(t *testing.T) {
	dirA := t.TempDir()
	filePath := filepath.Join(dirA, "a.txt")
	if err := os.WriteFile(filePath, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := [][]string{
		{},
		{dirA},
		{dirA, filePath},
		{dirA, filepath.Join(dirA, "missing")},
	}
	for _, args := range cases {
		var stdout, stderr bytes.Buffer
		code := run(args, nil, &stdout, &stderr)
		if code != 2 {
			t.Errorf("run(%v) exit code = %d, want 2", args, code)
		}
	}
}

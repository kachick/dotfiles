package safeguard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseLocalPort(t *testing.T) {
	valid := []struct {
		raw  string
		def  string
		want int
	}{
		{"", "18080", 18080},
		{"1", "18080", 1},
		{"18080", "18080", 18080},
		{"65535", "18080", 65535},
	}
	for _, tc := range valid {
		got, err := ParseLocalPort(tc.raw, tc.def)
		if err != nil {
			t.Errorf("ParseLocalPort(%q, %q) unexpected error: %v", tc.raw, tc.def, err)
		}
		if got != tc.want {
			t.Errorf("ParseLocalPort(%q, %q) = %d, want %d", tc.raw, tc.def, got, tc.want)
		}
	}

	invalid := []string{
		"0",
		"65536",
		"-1",
		"+18080",
		" 18080",
		"18080 ",
		"18080@evil.example/path#",
		"18080/foo",
		"abc",
	}
	for _, raw := range invalid {
		if got, err := ParseLocalPort(raw, "18080"); err == nil {
			t.Errorf("ParseLocalPort(%q) succeeded with %d, want error", raw, got)
		}
	}
}

func TestLocalLoopbackURL(t *testing.T) {
	got, err := LocalLoopbackURL("", "18080")
	if err != nil || got != "http://127.0.0.1:18080" {
		t.Fatalf("LocalLoopbackURL empty = (%q, %v), want (http://127.0.0.1:18080, nil)", got, err)
	}
	if _, err := LocalLoopbackURL("18080@attacker.invalid#", "18080"); err == nil {
		t.Fatal("expected SSRF payload to be rejected")
	}
}

func TestSafeChildPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	got, err := SafeChildPath(root, "dev-1")
	if err != nil {
		t.Fatalf("SafeChildPath valid failed: %v", err)
	}
	if want := filepath.Join(root, "dev-1"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "a\x00b", "/abs"} {
		if _, err := SafeChildPath(root, bad); err == nil {
			t.Errorf("SafeChildPath(%q, %q) succeeded, want error", root, bad)
		}
	}
}

func TestWriteFileAtomic_ReplacesSymlinkWithoutFollowing(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "outside.txt")
	if err := os.WriteFile(outside, []byte("original-outside\n"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}

	link := filepath.Join(dir, "target.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if err := WriteFileAtomic(link, []byte("new-content\n"), 0o600, 0o750); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}

	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat target: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("target is still a symlink")
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("target perm = %o, want 0600", info.Mode().Perm())
	}

	gotTarget, _ := os.ReadFile(link)
	if string(gotTarget) != "new-content\n" {
		t.Fatalf("target content = %q, want new-content\\n", gotTarget)
	}
	gotOutside, _ := os.ReadFile(outside)
	if string(gotOutside) != "original-outside\n" {
		t.Fatalf("outside file was modified via symlink: %q", gotOutside)
	}
}

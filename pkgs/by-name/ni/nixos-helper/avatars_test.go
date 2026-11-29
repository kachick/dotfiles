package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAssignUserAvatars(t *testing.T) {
	t.Run("picks least-used faces without duplicates and preserves existing users", func(t *testing.T) {
		tmp := t.TempDir()
		facesDir := filepath.Join(tmp, "faces")
		accountsDir := filepath.Join(tmp, "accounts")
		if err := os.MkdirAll(facesDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(facesDir, "a.png"), []byte("face-a"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(facesDir, "b.png"), []byte("face-b"), 0o644); err != nil {
			t.Fatal(err)
		}

		// Pre-populate alice with face-a so bob gets face-b.
		if err := os.MkdirAll(filepath.Join(accountsDir, "icons"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(accountsDir, "users"), 0o755); err != nil {
			t.Fatal(err)
		}
		aliceIcon := filepath.Join(accountsDir, "icons", "alice")
		if err := os.WriteFile(aliceIcon, []byte("face-a"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(accountsDir, "users", "alice"), []byte("[User]\nIcon="+aliceIcon+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Pre-populate carol with an empty Icon= line.
		if err := os.WriteFile(filepath.Join(accountsDir, "users", "carol"), []byte("[User]\nIcon=\nSystemAccount=false\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		opts := avatarOptions{pickIndex: func(int) int { return 0 }}
		if err := runAssignUserAvatars([]string{facesDir, accountsDir, "alice", "bob", "carol"}, opts); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		bobIconBytes, err := os.ReadFile(filepath.Join(accountsDir, "icons", "bob"))
		if err != nil {
			t.Fatal(err)
		}
		if string(bobIconBytes) != "face-b" {
			t.Fatalf("bob icon = %q, want %q", string(bobIconBytes), "face-b")
		}

		bobUserFile, err := os.ReadFile(filepath.Join(accountsDir, "users", "bob"))
		if err != nil {
			t.Fatal(err)
		}
		wantBobIcon := filepath.Join(accountsDir, "icons", "bob")
		if !strings.Contains(string(bobUserFile), "Icon="+wantBobIcon) {
			t.Fatalf("bob user file missing Icon=%s:\n%s", wantBobIcon, string(bobUserFile))
		}

		carolUserFile, err := os.ReadFile(filepath.Join(accountsDir, "users", "carol"))
		if err != nil {
			t.Fatal(err)
		}
		wantCarolIcon := filepath.Join(accountsDir, "icons", "carol")
		if !strings.Contains(string(carolUserFile), "Icon="+wantCarolIcon) {
			t.Fatalf("carol user file missing Icon=%s:\n%s", wantCarolIcon, string(carolUserFile))
		}
	})

	t.Run("inserts Icon under existing [User] section when missing", func(t *testing.T) {
		got := patchAccountsServiceUserFile("[User]\nSystemAccount=false\n", "/var/lib/AccountsService/icons/dave")
		want := "[User]\nIcon=/var/lib/AccountsService/icons/dave\nSystemAccount=false\n"
		if got != want {
			t.Fatalf("got:\n%s\nwant:\n%s", got, want)
		}
	})
}

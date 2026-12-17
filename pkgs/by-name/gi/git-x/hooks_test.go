package main

import (
	"strings"
	"testing"
)

func TestInitializeLinters(t *testing.T) {
	t.Run("returns linters covering title, message body, and diff against secrets and typos", func(t *testing.T) {
		line := "refs/heads/feature 1111111111111111111111111111111111111111 refs/heads/feature 2222222222222222222222222222222222222222"
		linters, err := initializeLinters(line, "main", "dev@example.com")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(linters) != 3 {
			t.Fatalf("got %d linters, want 3", len(linters))
		}

		expectedKeyTags := map[string]string{
			"prevent secrets in log and diff": "betterleaks",
			"prevent typos in log and diff":   "typos-commits",
			"prevent typos in branch name":    "typos-branch",
		}

		for key, wantTag := range expectedKeyTags {
			linter, ok := linters[key]
			if !ok {
				t.Errorf("missing expected linter key: %q", key)
				continue
			}
			if linter.Tag != wantTag {
				t.Errorf("linter %q tag = %q, want %q", key, linter.Tag, wantTag)
			}
		}
	})

	t.Run("skips deleted ref when localRef is (delete)", func(t *testing.T) {
		line := "(delete) 0000000000000000000000000000000000000000 refs/heads/feature 2222222222222222222222222222222222222222"
		linters, err := initializeLinters(line, "main", "dev@example.com")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if linters != nil {
			t.Errorf("got %v, want nil for deleted ref", linters)
		}
	})

	t.Run("skips deleted ref when localOid is SHA-1 zero OID", func(t *testing.T) {
		line := "refs/heads/feature " + zeroOIDSHA1 + " refs/heads/feature 2222222222222222222222222222222222222222"
		linters, err := initializeLinters(line, "main", "dev@example.com")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if linters != nil {
			t.Errorf("got %v, want nil for SHA-1 zero oid", linters)
		}
	})

	t.Run("skips deleted ref when localOid is SHA-256 zero OID", func(t *testing.T) {
		line := "refs/heads/feature " + zeroOIDSHA256 + " refs/heads/feature 2222222222222222222222222222222222222222"
		linters, err := initializeLinters(line, "main", "dev@example.com")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if linters != nil {
			t.Errorf("got %v, want nil for SHA-256 zero oid", linters)
		}
	})

	t.Run("returns error on invalid line format", func(t *testing.T) {
		line := "invalid input"
		_, err := initializeLinters(line, "main", "dev@example.com")
		if err == nil {
			t.Fatal("expected error on invalid input, got nil")
		}
	})

	t.Run("rejects ref names starting with hyphen or whitespace in email", func(t *testing.T) {
		line := "-bad 1111111111111111111111111111111111111111 refs/heads/feature 2222222222222222222222222222222222222222"
		if _, err := initializeLinters(line, "main", "dev@example.com"); err == nil {
			t.Fatal("expected error for ref starting with '-'")
		}
		goodLine := "refs/heads/feature 1111111111111111111111111111111111111111 refs/heads/feature 2222222222222222222222222222222222222222"
		if _, err := initializeLinters(goodLine, "main", "dev@example.com --all"); err == nil {
			t.Fatal("expected error for whitespace in email")
		}
	})
}

func TestPlamoServerURLValidation(t *testing.T) {
	t.Setenv("PLAMO_PORT", "18080@evil.invalid#")
	if _, err := plamoServerURL(); err == nil {
		t.Fatal("expected invalid PLAMO_PORT to fail")
	}

	t.Setenv("PLAMO_PORT", "18081")
	got, err := plamoServerURL()
	if err != nil || got != "http://127.0.0.1:18081" {
		t.Fatalf("plamoServerURL() = (%q, %v), want (http://127.0.0.1:18081, nil)", got, err)
	}
}

func TestRunPipedCommands(t *testing.T) {
	t.Run("passes stdout of first command to stdin of second command", func(t *testing.T) {
		out, err := runPipedCommands(
			[]string{"echo", "hello world"},
			[]string{"tr", "a-z", "A-Z"},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := string(out); got != "HELLO WORLD\n" {
			t.Errorf("got %q, want %q", got, "HELLO WORLD\n")
		}
	})

	t.Run("returns error when first command fails", func(t *testing.T) {
		_, err := runPipedCommands(
			[]string{"false"},
			[]string{"cat"},
		)
		if err == nil {
			t.Fatal("expected error when first command fails, got nil")
		}
	})
}

func TestExtractAddedDiffLines(t *testing.T) {
	truncatedWord := "er" + "ro"
	oldTypo := "rec" + "iev" + "e"

	t.Run("extracts only added hunk lines and drops truncated hunk headers, metadata, and deletions", func(t *testing.T) {
		patch := strings.Join([]string{
			"diff --git a/internal/gitcmd/gitcmd.go b/internal/gitcmd/gitcmd.go",
			"index 28a48b03..bee13bd1 100644",
			"--- a/internal/gitcmd/gitcmd.go",
			"+++ b/internal/gitcmd/gitcmd.go",
			"@@ -218 +218 @@ func DetectDefaultBranch(r *Runner, commonDir string, isBare bool) (string, " + truncatedWord,
			"-\t// " + oldTypo + " old typo",
			"+\t// receive fixed line",
			"+++added heading",
			`\ No newline at end of file`,
			"diff --git a/other.txt b/other.txt",
			"new file mode 100644",
			"index 0000000..1111111",
			"--- /dev/null",
			"+++ b/other.txt",
			"@@ -0,0 +1 @@",
			"+plain added line",
		}, "\n") + "\n"

		got, err := extractAddedDiffLines(strings.NewReader(patch))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := "\t// receive fixed line\n++added heading\nplain added line\n"
		if string(got) != want {
			t.Errorf("got:\n%q\nwant:\n%q", string(got), want)
		}
	})

	t.Run("handles added lines exceeding default bufio.Scanner token limit", func(t *testing.T) {
		longBody := strings.Repeat("a", 80*1024)
		patch := "diff --git a/long.txt b/long.txt\n@@ -0,0 +1 @@\n+" + longBody + "\n"

		got, err := extractAddedDiffLines(strings.NewReader(patch))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(got) != longBody+"\n" {
			t.Errorf("got length %d, want %d", len(got), len(longBody)+1)
		}
	})
}

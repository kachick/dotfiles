package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParsePorcelainV2Status(t *testing.T) {
	t.Run("clean with ahead and behind", func(t *testing.T) {
		raw := "# branch.head main\x00# branch.ab +2 -1\x00"
		branch, changed, untracked, ahead, behind, err := parsePorcelainV2Status([]byte(raw))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if branch != "main" || changed != 0 || untracked != 0 || ahead != 2 || behind != 1 {
			t.Fatalf("got branch=%q changed=%d untracked=%d ahead=%d behind=%d", branch, changed, untracked, ahead, behind)
		}
	})

	t.Run("rename skips origPath token", func(t *testing.T) {
		raw := strings.Join([]string{
			"# branch.head feat",
			"2 R. N... 100644 100644 100644 abc def R100 new.txt",
			"? old-lookalike.txt",
			"1 .M N... 100644 100644 100644 abc def mod.txt",
			"? real-untracked.txt",
		}, "\x00") + "\x00"
		branch, changed, untracked, _, _, err := parsePorcelainV2Status([]byte(raw))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// "? old-lookalike.txt" is the origPath of the rename entry and must not count as untracked.
		if branch != "feat" || changed != 2 || untracked != 1 {
			t.Fatalf("got branch=%q changed=%d untracked=%d, want feat/2/1", branch, changed, untracked)
		}
	})

	t.Run("malformed ahead count fails", func(t *testing.T) {
		raw := "# branch.head main\x00# branch.ab +oops -0\x00"
		if _, _, _, _, _, err := parsePorcelainV2Status([]byte(raw)); err == nil {
			t.Fatal("expected error for malformed ahead count")
		}
	})
}

func TestLoadReposConfigRejectsUnknownMembers(t *testing.T) {
	dir := t.TempDir()
	badPath := filepath.Join(dir, "bad.json")
	writeTestFile(t, badPath, `{"repos": ["github.com/a/b"], "unknown": true}`)
	if _, err := loadReposConfig(badPath, nil); err == nil {
		t.Fatal("expected error for unknown JSON member")
	}

	goodPath := filepath.Join(dir, "good.json")
	writeTestFile(t, goodPath, `{"repos": ["github.com/a/b"]}`)
	cfg, err := loadReposConfig(goodPath, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(cfg.Repos, []string{"github.com/a/b"}) {
		t.Fatalf("got %v, want [github.com/a/b]", cfg.Repos)
	}

	stdinCfg, err := loadReposConfig("-", strings.NewReader(`{"repos": ["owner/repo"]}`))
	if err != nil {
		t.Fatalf("unexpected stdin error: %v", err)
	}
	if !slices.Equal(stdinCfg.Repos, []string{"owner/repo"}) {
		t.Fatalf("got %v, want [owner/repo]", stdinCfg.Repos)
	}

	if _, err := loadReposConfig("-", strings.NewReader(strings.Repeat(" ", maxReposConfigBytes+1))); err == nil {
		t.Fatal("expected error for oversized stdin config")
	}
}

func TestResolveConfigRepoPath(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "github.com", "owner", "repo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("mkdir target: %v", err)
	}

	for _, entry := range []string{"github.com/owner/repo", "owner/repo", "https://github.com/owner/repo"} {
		got, err := resolveConfigRepoPath(entry, []string{root})
		if err != nil {
			t.Fatalf("resolve %q: unexpected error: %v", entry, err)
		}
		if got != target {
			t.Fatalf("resolve %q: got %q, want %q", entry, got, target)
		}
	}

	missing, err := resolveConfigRepoEntry("owner/new-repo", []string{root}, true)
	if err != nil {
		t.Fatalf("resolve missing with allowMissing: %v", err)
	}
	wantMissingDir := filepath.Join(root, "github.com", "owner", "new-repo")
	if missing.dir != wantMissingDir || missing.cloneURL != "https://github.com/owner/new-repo.git" {
		t.Fatalf("unexpected missing resolution: %+v", missing)
	}

	if _, err := resolveConfigRepoEntry("owner/new-repo", []string{root}, false); err == nil {
		t.Fatal("expected error for missing repo when allowMissing is false")
	}

	for _, bad := range []string{"", ".", "..", "../escape", "github.com/../../etc", "a\x00b"} {
		if _, err := resolveConfigRepoPath(bad, []string{root}); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestLimitedBufferCapsOutput(t *testing.T) {
	buf := &limitedBuffer{limit: 5}
	n, err := buf.Write([]byte("abcdefg"))
	if err != nil || n != 7 {
		t.Fatalf("got n=%d err=%v, want n=7 err=nil", n, err)
	}
	if !buf.truncated || buf.String() != "abcde" {
		t.Fatalf("got truncated=%v content=%q, want true abcde", buf.truncated, buf.String())
	}
}

func TestReposCompletion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := runGitX([]string{"__complete", "repos", ""}, nil, &stdout, &stderr); err != nil {
		t.Fatalf("completion failed: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "status\t") || !strings.Contains(out, "sync\t") || !strings.Contains(out, "wt\t") || !strings.Contains(out, "exec\t") {
		t.Fatalf("expected status, sync, wt, and exec completions, got:\n%s", out)
	}

	stdout.Reset()
	stderr.Reset()
	if err := runGitX([]string{"__complete", "repos", "wt", ""}, nil, &stdout, &stderr); err != nil {
		t.Fatalf("wt completion failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "add\t") {
		t.Fatalf("expected repos wt add completion, got:\n%s", stdout.String())
	}
}

func TestValidateReposWorktreeName(t *testing.T) {
	for _, good := range []string{"a1b2c3", "apply-workflows-2b1d707", "feat/rollout-123"} {
		if err := validateReposWorktreeName(good); err != nil {
			t.Fatalf("expected %q to be valid, got: %v", good, err)
		}
	}
	for _, bad := range []string{"", "-", "-flag", ".", "..", ".hidden", "a..b", "a b", "a\x00b", "bad~name", "bad:name"} {
		if err := validateReposWorktreeName(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

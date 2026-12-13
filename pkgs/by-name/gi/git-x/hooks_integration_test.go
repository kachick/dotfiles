//go:build integration

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckCommitsTypos(t *testing.T) {
	truncatedWord := "er" + "ro"
	oldTypo := "rec" + "iev" + "e"

	t.Run("sends commit messages and added lines to typos without hunk headers or deleted lines", func(t *testing.T) {
		isolateEnv(t)

		temp := t.TempDir()
		repoDir := filepath.Join(temp, "repo")
		runGit(t, temp, "init", "-b", "main", repoDir)
		runGit(t, repoDir, "config", "user.name", "Tester")
		runGit(t, repoDir, "config", "user.email", "dev@example.com")

		sourcePath := filepath.Join(repoDir, "sample.go")
		writeTestFile(t, sourcePath, strings.Join([]string{
			"package sample",
			"",
			"func DetectDefaultBranch(r *Runner, commonDir string, isBare bool) (string, error) {",
			"\t// " + oldTypo + " old typo",
			"\treturn \"main\", nil",
			"}",
			"",
		}, "\n"))
		runGit(t, repoDir, "add", "sample.go")
		runGit(t, repoDir, "commit", "--no-gpg-sign", "-m", "Add initial sample")
		baseCommit := runGit(t, repoDir, "rev-parse", "HEAD")

		writeTestFile(t, sourcePath, strings.Join([]string{
			"package sample",
			"",
			"func DetectDefaultBranch(r *Runner, commonDir string, isBare bool) (string, error) {",
			"\t// receive fixed comment",
			"\treturn \"main\", nil",
			"}",
			"",
		}, "\n"))
		runGit(t, repoDir, "add", "sample.go")
		runGit(t, repoDir, "commit", "--no-gpg-sign", "-m", "Fix comment spelling")

		binDir := filepath.Join(temp, "bin")
		capturedInput := filepath.Join(temp, "typos-stdin.txt")
		fakeTypos := filepath.Join(binDir, "typos")
		writeTestFile(t, fakeTypos, "#!/bin/sh\ncat > \""+capturedInput+"\"\n")
		if err := os.Chmod(fakeTypos, 0o755); err != nil {
			t.Fatalf("chmod fake typos: %v", err)
		}

		origConfigPath := TyposConfigPath
		TyposConfigPath = filepath.Join(temp, "typos.toml")
		t.Cleanup(func() {
			TyposConfigPath = origConfigPath
		})
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Chdir(repoDir)

		if out, err := checkCommitsTypos(baseCommit, "HEAD", "dev@example.com"); err != nil {
			t.Fatalf("checkCommitsTypos failed: %v: %s", err, string(out))
		}

		got := readTestFile(t, capturedInput)
		if !strings.Contains(got, "Fix comment spelling") {
			t.Errorf("expected commit message in typos input, got:\n%s", got)
		}
		if !strings.Contains(got, "// receive fixed comment") {
			t.Errorf("expected added diff line in typos input, got:\n%s", got)
		}
		for _, unwanted := range []string{"@@", "DetectDefaultBranch", truncatedWord, oldTypo, "diff --git"} {
			if strings.Contains(got, unwanted) {
				t.Errorf("unexpected %q in typos input:\n%s", unwanted, got)
			}
		}
	})
}

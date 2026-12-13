//go:build integration

package main

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestBashCompletionBehavior(t *testing.T) {
	syntaxCmd := exec.Command("bash", "-n")
	syntaxCmd.Stdin = strings.NewReader(bashCompletionScript)
	if out, err := syntaxCmd.CombinedOutput(); err != nil {
		t.Fatalf("bash -n failed: %v\n%s", err, string(out))
	}

	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "git-x")
	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build git-x failed: %v\n%s", err, string(out))
	}

	cases := []struct {
		name      string
		words     string
		cword     int
		gitCmdIdx int
		wantAll   []string
		wantNone  []string
	}{
		{
			name:     "top-level subcommands",
			words:    `("` + binPath + `" "")`,
			cword:    1,
			wantAll:  []string{"menu", "wt", "get", "hooks", "completion", "help"},
			wantNone: []string{"_cd-helper", "__complete"},
		},
		{
			name:      "git x top-level subcommands",
			words:     `("git" "x" "")`,
			cword:     2,
			gitCmdIdx: 1,
			wantAll:   []string{"menu", "wt", "get", "hooks", "completion", "help"},
			wantNone:  []string{"_cd-helper", "__complete"},
		},
		{
			name:      "git -C repo x wt add flags",
			words:     `("git" "-C" "repo" "x" "wt" "add" "--")`,
			cword:     6,
			gitCmdIdx: 3,
			wantAll:   []string{"--branch", "--base", "--trust", "--interactive", "--help"},
		},
		{
			name:    "wt subcommands",
			words:   `("` + binPath + `" "wt" "")`,
			cword:   2,
			wantAll: []string{"list", "add", "pr", "promote", "path", "help"},
		},
		{
			name:    "wt add flags",
			words:   `("` + binPath + `" "wt" "add" "--")`,
			cword:   3,
			wantAll: []string{"--branch", "--base", "--trust", "--interactive", "--help"},
		},
		{
			name:    "menu --mode values",
			words:   `("` + binPath + `" "menu" "--mode" "")`,
			cword:   3,
			wantAll: []string{"worktrees", "branches", "commits", "tags", "prs", "repos"},
		},
		{
			name:    "menu --mode= prefix values",
			words:   `("` + binPath + `" "menu" "--mode=w")`,
			cword:   2,
			wantAll: []string{"--mode=worktrees"},
		},
		{
			name:    "completion shell argument",
			words:   `("` + binPath + `" "completion" "")`,
			cword:   2,
			wantAll: []string{"bash", "zsh"},
		},
		{
			name:    "hooks pre-push subcommands",
			words:   `("` + binPath + `" "hooks" "pre-push" "")`,
			cword:   3,
			wantAll: []string{"betterleaks", "typos-commits", "typos-branch"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var setup string
			if tc.gitCmdIdx > 0 {
				setup = "PATH=" + strconv.Quote(binDir) + ":\"$PATH\"\n" +
					"words=" + tc.words + "\n" +
					"cword=" + strconv.Itoa(tc.cword) + "\n" +
					"__git_cmd_idx=" + strconv.Itoa(tc.gitCmdIdx) + "\n"
			} else {
				setup = "COMP_WORDS=" + tc.words + "\n" +
					"COMP_CWORD=" + strconv.Itoa(tc.cword) + "\n"
			}

			driver := bashCompletionScript + "\n" +
				setup +
				"_git_x\n" +
				"printf '%s\\n' \"${COMPREPLY[@]}\"\n"

			cmd := exec.Command("bash", "-c", driver)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("bash completion execution failed: %v\n%s", err, string(out))
			}

			got := strings.Fields(string(out))
			for _, want := range tc.wantAll {
				if !slices.Contains(got, want) {
					t.Errorf("expected %q in COMPREPLY %v", want, got)
				}
			}
			for _, forbidden := range tc.wantNone {
				if slices.Contains(got, forbidden) {
					t.Errorf("unexpected %q in COMPREPLY %v", forbidden, got)
				}
			}
		})
	}
}

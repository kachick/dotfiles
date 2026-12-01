package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildSystemPrompt(t *testing.T) {
	got := buildSystemPrompt("")
	want := "[plamo-translate]\ntarget_lang=ja\nform=plain"
	if got != want {
		t.Errorf("buildSystemPrompt(\"\") = %q, want %q", got, want)
	}

	gotWithContext := buildSystemPrompt("Git commit message")
	wantWithContext := "[plamo-translate]\ntarget_lang=ja\nform=plain\n---\nGit commit message"
	if gotWithContext != wantWithContext {
		t.Errorf("buildSystemPrompt(ctx) = %q, want %q", gotWithContext, wantWithContext)
	}
}

func TestBuildCommitContext(t *testing.T) {
	got := buildCommitContext("invalid-non-existent-ref-000", "")
	if got != "Git commit message" {
		t.Errorf("expected fallback context for invalid ref, got: %q", got)
	}

	isolateEnv(t)
	repoDir := filepath.Join(t.TempDir(), "repo")
	initSeedRepo(t, repoDir, "main")

	gotHead := buildCommitContext("HEAD", repoDir)
	if !strings.HasPrefix(gotHead, "Git commit message") {
		t.Errorf("expected context to start with 'Git commit message', got: %q", gotHead)
	}
}

func TestParseShowArgs(t *testing.T) {
	tests := []struct {
		name            string
		args            []string
		wantJa          bool
		wantRef         string
		wantPlaceholder string
		wantColumns     int
		wantGitArgs     []string
	}{
		{
			name:            "empty args",
			args:            []string{},
			wantJa:          false,
			wantRef:         "HEAD",
			wantPlaceholder: "",
			wantColumns:     0,
			wantGitArgs:     nil,
		},
		{
			name:            "ja flag with placeholder and ref",
			args:            []string{"--ja", "--placeholder", "翻訳中...", "--columns", "120", "HEAD~1"},
			wantJa:          true,
			wantRef:         "HEAD~1",
			wantPlaceholder: "翻訳中...",
			wantColumns:     120,
			wantGitArgs:     []string{"HEAD~1"},
		},
		{
			name:            "ja flag with placeholder equal and git flag",
			args:            []string{"--ja", "--placeholder=翻訳中...", "--columns=100", "--stat"},
			wantJa:          true,
			wantRef:         "HEAD",
			wantPlaceholder: "翻訳中...",
			wantColumns:     100,
			wantGitArgs:     []string{"--stat"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseShowArgs(tt.args)
			if got.ja != tt.wantJa {
				t.Errorf("parseShowArgs().ja = %v, want %v", got.ja, tt.wantJa)
			}
			if got.ref != tt.wantRef {
				t.Errorf("parseShowArgs().ref = %q, want %q", got.ref, tt.wantRef)
			}
			if got.placeholder != tt.wantPlaceholder {
				t.Errorf("parseShowArgs().placeholder = %q, want %q", got.placeholder, tt.wantPlaceholder)
			}
			if got.columns != tt.wantColumns {
				t.Errorf("parseShowArgs().columns = %d, want %d", got.columns, tt.wantColumns)
			}
			if len(got.gitArgs) != len(tt.wantGitArgs) {
				t.Errorf("parseShowArgs().gitArgs = %v, want %v", got.gitArgs, tt.wantGitArgs)
			}
		})
	}
}

func TestRunShow_PlaceholderAndPlain(t *testing.T) {
	isolateEnv(t)
	repoDir := filepath.Join(t.TempDir(), "repo")
	initSeedRepo(t, repoDir, "main")

	var stdout, stderr bytes.Buffer
	if err := runShow([]string{"--ja", "--placeholder", "翻訳待機中...", "HEAD"}, repoDir, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("runShow --ja --placeholder failed: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "<ja>") || !strings.Contains(out, "翻訳待機中...") || !strings.Contains(out, "</ja>") {
		t.Errorf("expected placeholder in output, got: %s", out)
	}

	stdout.Reset()
	stderr.Reset()
	if err := runShow([]string{"--stat", "HEAD"}, repoDir, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("runShow plain failed: %v", err)
	}
	if strings.Contains(stdout.String(), "<ja>") || !strings.Contains(stdout.String(), "Initial commit") {
		t.Errorf("unexpected plain show output:\n%s", stdout.String())
	}
}

func TestExtractShowRef(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"empty args", []string{}, "HEAD"},
		{"single ref", []string{"main"}, "main"},
		{"flags before ref", []string{"--ja", "--stat", "abc1234"}, "abc1234"},
		{"only flags", []string{"--stat", "--color=always"}, "HEAD"},
		{"ref with flags after", []string{"HEAD~1", "--stat"}, "HEAD~1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractShowRef(tt.args)
			if got != tt.want {
				t.Errorf("extractShowRef(%v) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}

func TestFormatTranslationBlock(t *testing.T) {
	input := "タイトル\n\n- 箇条書き1\n- 箇条書き2"
	got := formatTranslationBlock(input)

	if !strings.HasPrefix(got, ansiCyan+"<ja>"+ansiReset) {
		t.Errorf("expected <ja> opening tag, got: %s", got)
	}
	if !strings.HasSuffix(got, ansiCyan+"</ja>"+ansiReset) {
		t.Errorf("expected </ja> closing tag, got: %s", got)
	}
	if !strings.Contains(got, ansiCyan+"タイトル"+ansiReset) {
		t.Errorf("expected line to be cyan, got: %s", got)
	}
	if !strings.Contains(got, "\n\n") {
		t.Errorf("expected empty line to be preserved, got: %s", got)
	}
}

func TestInjectTranslation(t *testing.T) {
	t.Run("with diff", func(t *testing.T) {
		gitShow := "commit 1234567\nAuthor: John\nDate: 2026-01-01\n\n    Subject\n\n    Body line\n\ndiff --git a/file b/file\nindex 111..222 100644\n--- a/file\n+++ b/file\n@@ -1 +1 @@\n-old\n+new"
		block := "<ja>\n翻訳テキスト\n</ja>"

		got := injectTranslation(gitShow, block)

		if !strings.Contains(got, "    Body line\n\n<ja>\n翻訳テキスト\n</ja>\n\ndiff --git a/file b/file") {
			t.Errorf("unexpected placement of translation block:\n%s", got)
		}
	})

	t.Run("empty commit without diff", func(t *testing.T) {
		gitShow := "commit 1234567\nAuthor: John\nDate: 2026-01-01\n\n    Empty commit"
		block := "<ja>\n空コミット\n</ja>"

		got := injectTranslation(gitShow, block)

		if !strings.HasSuffix(got, "\n\n<ja>\n空コミット\n</ja>") {
			t.Errorf("expected block at the end of git show, got:\n%s", got)
		}
	})
}

func TestInjectTranslationLayout(t *testing.T) {
	gitShow := "commit 1234567\nAuthor: John\nDate: 2026-01-01\n\n    Subject line\n\n    Body line\n\ndiff --git a/file b/file\n-old\n+new"
	jaText := "件名の翻訳\n\n本文の翻訳"

	t.Run("narrow falls back to stacked layout", func(t *testing.T) {
		got := injectTranslationLayout(gitShow, jaText, 80)
		if !strings.Contains(got, "<ja>") || strings.Contains(got, "│") {
			t.Errorf("expected stacked layout for 80 cols, got:\n%s", got)
		}
	})

	t.Run("wide uses side-by-side above diff", func(t *testing.T) {
		got := injectTranslationLayout(gitShow, jaText, 120)
		if strings.Contains(got, "<ja>") {
			t.Errorf("did not expect stacked <ja> tags in wide layout:\n%s", got)
		}
		if !strings.Contains(got, "│") {
			t.Errorf("expected side-by-side separator in wide layout:\n%s", got)
		}
		idxSep := strings.Index(got, "│")
		idxDiff := strings.Index(got, "diff --git a/file b/file")
		if idxSep == -1 || idxDiff == -1 || idxSep > idxDiff {
			t.Errorf("expected side-by-side block above diff, got:\n%s", got)
		}
		// Verify left column alignment across rows (120 cols -> leftMargin 2, sepWidth 3 -> leftWidth 57, before sep = 59).
		for line := range strings.SplitSeq(got, "\n") {
			if !strings.Contains(line, "│") {
				continue
			}
			clean := ansiRegex.ReplaceAllString(line, "")
			before, _, ok := strings.Cut(clean, " │ ")
			if !ok {
				t.Errorf("missing padded separator in line %q", clean)
				continue
			}
			if w := displayWidth(before); w != 59 {
				t.Errorf("left column display width = %d, want 59 in line %q", w, clean)
			}
		}
	})
}

func TestUnwrapCommitMessageForTranslation(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name: "wrapped English paragraph and list continuations",
			input: strings.Join([]string{
				"Improve translation line wrapping",
				"",
				"When commit messages follow the 50/72 rule, sentences are",
				"often wrapped in the middle of a clause. Local models",
				"handle unwrapped paragraphs much better.",
				"",
				"- Unwrap wrapped lines in plain English paragraphs before",
				"  sending them to PLaMo-3.",
				"- Keep code blocks and trailers untouched.",
				"1. Ordered list items also join their",
				"   wrapped continuation lines.",
				"",
				"Resolves #123",
				"Co-authored-by: Alice <alice@example.com>",
				"Assisted-by: Antigravity:gemini-4-neon",
			}, "\n"),
			want: strings.Join([]string{
				"Improve translation line wrapping",
				"",
				"When commit messages follow the 50/72 rule, sentences are often wrapped in the middle of a clause. Local models handle unwrapped paragraphs much better.",
				"",
				"- Unwrap wrapped lines in plain English paragraphs before sending them to PLaMo-3.",
				"- Keep code blocks and trailers untouched.",
				"1. Ordered list items also join their wrapped continuation lines.",
				"",
				"Resolves #123",
				"Co-authored-by: Alice <alice@example.com>",
				"Assisted-by: Antigravity:gemini-4-neon",
			}, "\n"),
		},
		{
			name: "subject without blank line stays separate",
			input: strings.Join([]string{
				"Fix parser edge case",
				"This body starts on line two",
				"and continues on line three.",
			}, "\n"),
			want: strings.Join([]string{
				"Fix parser edge case",
				"This body starts on line two and continues on line three.",
			}, "\n"),
		},
		{
			name: "fenced code, indented code, quotes, headings, and URLs stay intact",
			input: strings.Join([]string{
				"Keep structural blocks intact",
				"",
				"# Details",
				"> Quoted line one",
				"> Quoted line two",
				"",
				"    indented code line 1",
				"    indented code line 2",
				"",
				"```go",
				"func a() {}",
				"",
				"func b() {}",
				"```",
				"",
				"https://example.com/one",
				"https://example.com/two",
			}, "\n"),
			want: strings.Join([]string{
				"Keep structural blocks intact",
				"",
				"# Details",
				"> Quoted line one",
				"> Quoted line two",
				"",
				"    indented code line 1",
				"    indented code line 2",
				"",
				"```go",
				"func a() {}",
				"",
				"func b() {}",
				"```",
				"",
				"https://example.com/one",
				"https://example.com/two",
			}, "\n"),
		},
		{
			name: "deeply indented line under list item is not joined",
			input: strings.Join([]string{
				"Keep nested code under list",
				"",
				"- Run the command:",
				"    git status",
			}, "\n"),
			want: strings.Join([]string{
				"Keep nested code under list",
				"",
				"- Run the command:",
				"    git status",
			}, "\n"),
		},
		{
			name: "Japanese lines are left untouched",
			input: strings.Join([]string{
				"翻訳の改行処理を改善",
				"",
				"英文のハードラップを解除する。",
				"日本語の行はスペース結合しない。",
			}, "\n"),
			want: strings.Join([]string{
				"翻訳の改行処理を改善",
				"",
				"英文のハードラップを解除する。",
				"日本語の行はスペース結合しない。",
			}, "\n"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := unwrapCommitMessageForTranslation(tt.input)
			if got != tt.want {
				t.Errorf("unwrapCommitMessageForTranslation() mismatch\ngot:\n%s\n\nwant:\n%s", got, tt.want)
			}
		})
	}
}

func TestInjectSideBySideTranslation_ParagraphAndListAlignment(t *testing.T) {
	gitShow := strings.Join([]string{
		"commit 1234567",
		"Author: John",
		"Date: 2026-01-01",
		"",
		"    Improve wrapping",
		"",
		"    First paragraph line one",
		"    first paragraph line two",
		"    first paragraph line three.",
		"",
		"    - First bullet wrapped",
		"      onto a second line.",
		"    - Second bullet item.",
		"",
		"    Assisted-by: Antigravity:gemini-4-neon",
	}, "\n")

	jaText := strings.Join([]string{
		"折り返しを改善",
		"",
		"最初の段落の翻訳。",
		"",
		"- 1つ目の箇条書き。",
		"- 2つ目の箇条書き。",
		"",
		"Assisted-by: Antigravity:gemini-4-neon",
	}, "\n")

	got := injectSideBySideTranslation(gitShow, jaText, 120)

	var leftRows, rightRows []string
	for line := range strings.SplitSeq(got, "\n") {
		if !strings.Contains(line, "│") {
			continue
		}
		clean := ansiRegex.ReplaceAllString(line, "")
		before, after, ok := strings.Cut(clean, " │ ")
		if !ok {
			t.Fatalf("missing separator in row: %q", clean)
		}
		leftRows = append(leftRows, strings.TrimSpace(before))
		rightRows = append(rightRows, strings.TrimSpace(after))
	}

	findRow := func(rows []string, prefix string) int {
		for i, r := range rows {
			if strings.HasPrefix(r, prefix) {
				return i
			}
		}
		return -1
	}

	pairs := [][2]string{
		{"Improve wrapping", "折り返しを改善"},
		{"First paragraph line one", "最初の段落の翻訳。"},
		{"- First bullet wrapped", "- 1つ目の箇条書き。"},
		{"- Second bullet item.", "- 2つ目の箇条書き。"},
		{"Assisted-by:", "Assisted-by:"},
	}
	for _, p := range pairs {
		li := findRow(leftRows, p[0])
		ri := findRow(rightRows, p[1])
		if li == -1 || ri == -1 {
			t.Fatalf("expected pair (%q, %q) in output, got rows:\nleft=%v\nright=%v", p[0], p[1], leftRows, rightRows)
		}
		if li != ri {
			t.Errorf("pair (%q, %q) misaligned: left row %d != right row %d\nleft=%v\nright=%v", p[0], p[1], li, ri, leftRows, rightRows)
		}
	}

	// Mismatched block counts (e.g. single-line placeholder) fall back without dropping lines.
	fallback := injectSideBySideTranslation(gitShow, "翻訳待機中 (PLaMo-3)...", 120)
	if !strings.Contains(fallback, "翻訳待機中 (PLaMo-3)...") || !strings.Contains(fallback, "Second bullet item.") {
		t.Errorf("fallback layout lost content:\n%s", fallback)
	}
}

func TestInjectSideBySideTranslation_IndentsMessageLinesForDiffParsers(t *testing.T) {
	gitShow := strings.Join([]string{
		"commit 534beff12328cc0b7a241bbe32cc9b070ac59a02",
		"Author: Test <test@example.com>",
		"Date:   2026-12-01 19:50:46 +0900",
		"",
		"    Unwrap commit lines",
		"",
		"    Join wrapped English prose before sending",
		"    commit messages to PLaMo-3.",
		"    --- divider line",
		"    @@ not a hunk",
	}, "\n")
	jaText := strings.Join([]string{
		"行折り返しを解除",
		"",
		"翻訳テキスト。",
	}, "\n")

	got := injectSideBySideTranslation(gitShow, jaText, 120)

	for line := range strings.SplitSeq(got, "\n") {
		if !strings.Contains(line, "│") {
			continue
		}
		clean := ansiRegex.ReplaceAllString(line, "")
		if !strings.HasPrefix(clean, "  ") {
			t.Errorf("side-by-side message row must stay indented to avoid diff/header misdetection by riff and bat, got: %q", clean)
		}
	}
}

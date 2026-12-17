package main

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunResolveConflict_MatchesAllGitConflictMarkers(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg not installed")
	}

	workDir := t.TempDir()
	writeTestFile(t, filepath.Join(workDir, "merge.txt"), "before\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> branch\n")
	writeTestFile(t, filepath.Join(workDir, "stash.txt"), "<<<<<<< Updated upstream\nupstream\n=======\nstashed\n>>>>>>> Stashed changes\n")
	writeTestFile(t, filepath.Join(workDir, "apply3way.txt"), "line1\nline2\n<<<<<<< ours\nours\n=======\ntheirs\n>>>>>>> theirs\n")
	writeTestFile(t, filepath.Join(workDir, "custom.txt"), "<<<<<<<<< HEAD\nours\n=========\ntheirs\n>>>>>>>>> branch\n")
	writeTestFile(t, filepath.Join(workDir, "bare_crlf.txt"), "<<<<<<<\r\nours\r\n=======\r\ntheirs\r\n>>>>>>>\r\n")
	writeTestFile(t, filepath.Join(workDir, "false_positive.txt"), "  <<<<<<< HEAD\n<<<<<< HEAD\n<<<<<<<no-space\n")

	installFakeTool(t, "git", `
printf '%s\n' merge.txt stash.txt apply3way.txt custom.txt bare_crlf.txt false_positive.txt
`)
	hxLog := installFakeTool(t, "hx", "")

	var stdout, stderr bytes.Buffer
	if err := runResolveConflict(nil, workDir, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("runResolveConflict failed: %v, stderr: %s", err, stderr.String())
	}

	logged := readTestFile(t, hxLog)
	wantLocations := []string{
		"merge.txt:2:1",
		"stash.txt:1:1",
		"apply3way.txt:3:1",
		"custom.txt:1:1",
		"bare_crlf.txt:1:1",
	}
	for _, want := range wantLocations {
		if !strings.Contains(logged, want) {
			t.Errorf("hx args %q missing expected conflict location %q", logged, want)
		}
	}
	if strings.Contains(logged, "false_positive.txt") {
		t.Errorf("hx args %q unexpectedly included non-conflict file false_positive.txt", logged)
	}
}

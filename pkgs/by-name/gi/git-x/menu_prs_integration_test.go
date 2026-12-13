//go:build integration

package main

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestMenuPRFzfFilter(t *testing.T) {
	args := menuPRFzfArgs("/bin/git-x", "/repo/wt", "kachick/nixpkgs", true, false, "")

	// Verify fzf accepts the load binding syntax and extracts the PR number after the 4 header lines.
	prInput := "\nShowing 1 of 1 open pull request in kachick/nixpkgs\n\nID\tTITLE\n#571550\tUpdate foo\n"
	filterArgs := append([]string{"--filter=Update foo"}, args...)
	cmd := exec.Command("fzf", filterArgs...)
	cmd.Stdin = strings.NewReader(prInput)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("fzf --filter with menuPRFzfArgs failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 || lines[1] != "#571550" {
		t.Errorf("fzf PR filter output = %q, want [Update foo #571550]", lines)
	}

	// Verify formatted load errors stay inside the 4 header lines and produce zero selectable items.
	errInput := formatMenuPRLoadError("kachick/nixpkgs", errors.New("network timeout\ncheck connection"))
	errFilterArgs := append([]string{"--filter=Failed"}, args...)
	errCmd := exec.Command("fzf", errFilterArgs...)
	errCmd.Stdin = strings.NewReader(errInput)
	errOut, err := errCmd.Output()
	if err == nil {
		t.Fatalf("expected no selectable match for error header, got output %q", string(errOut))
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("expected fzf exit code 1 (no match), got err=%v output=%q", err, string(errOut))
	}
}

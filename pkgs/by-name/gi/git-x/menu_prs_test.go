package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kachick/dotfiles/pkgs/by-name/gi/git-x/internal/gitcmd"
)

func TestMenuPRFzfArgs(t *testing.T) {
	args := menuPRFzfArgs("/bin/git-x", "/repo/wt", "kachick/nixpkgs", true, false, "")
	for _, want := range []string{
		"--border-label=⏳ Loading PRs — origin (kachick/nixpkgs) (Ctrl-G)",
		"--ghost=" + menuPRLoadingGhost,
		"--header-lines=4",
		"--bind=load:change-border-label[🔀 Pull Requests — origin (kachick/nixpkgs) (Ctrl-G)]+change-ghost()",
	} {
		if !slices.Contains(args, want) {
			t.Errorf("menuPRFzfArgs missing %q in %v", want, args)
		}
	}

	if _, err := exec.LookPath("fzf"); err != nil {
		t.Skip("fzf not in PATH")
	}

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

func TestFormatMenuPRLoadError(t *testing.T) {
	formatted := formatMenuPRLoadError("kachick/dotfiles", errors.New("line 1\nline 2\tline 3\nline 4\nline 5"))
	lineCount := strings.Count(formatted, "\n")
	if lineCount != menuPRHeaderLines {
		t.Fatalf("formatMenuPRLoadError line count = %d, want %d:\n%q", lineCount, menuPRHeaderLines, formatted)
	}
	if !strings.Contains(formatted, "Failed to load pull requests (kachick/dotfiles)") {
		t.Errorf("formatted error missing repo title:\n%s", formatted)
	}
	if !strings.Contains(formatted, "line 1 line 2 line 3 line 4 line 5") {
		t.Errorf("formatted error did not collapse multiline detail:\n%s", formatted)
	}
}

func TestMenuPRPipelineHelperProcess(t *testing.T) {
	mode := os.Getenv("GIT_X_TEST_PR_PIPE_MODE")
	if mode == "" {
		return
	}
	switch mode {
	case "cancel":
		os.Exit(130)
	case "switch-after-stdin":
		data, _ := io.ReadAll(os.Stdin)
		if !strings.Contains(string(data), "Failed to load pull requests") {
			os.Exit(2)
		}
		_, _ = io.WriteString(os.Stdout, "\nctrl-w\n\n")
		os.Exit(0)
	default:
		os.Exit(99)
	}
}

func helperPRPipeCommand(t *testing.T, mode string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestMenuPRPipelineHelperProcess$")
	cmd.Env = append(os.Environ(), "GIT_X_TEST_PR_PIPE_MODE="+mode)
	return cmd
}

func TestRunMenuPRPipelineEarlyCancel(t *testing.T) {
	consumer := helperPRPipeCommand(t, "cancel")
	canceled := make(chan struct{})

	done := make(chan error, 1)
	go func() {
		_, err := runMenuPRPipeline(context.Background(), consumer, "kachick/dotfiles", func(ctx context.Context) ([]byte, error) {
			<-ctx.Done()
			close(canceled)
			return nil, ctx.Err()
		})
		done <- err
	}()

	select {
	case err := <-done:
		if !errors.Is(err, gitcmd.ErrSelectionCanceled) {
			t.Fatalf("runMenuPRPipeline() err = %v, want ErrSelectionCanceled", err)
		}
	case <-time.After(2 * time.Second):
		if consumer.Process != nil {
			_ = consumer.Process.Kill()
		}
		t.Fatal("runMenuPRPipeline() did not return promptly after early cancel")
	}

	select {
	case <-canceled:
	default:
		t.Fatal("expected listFn context to be canceled when fzf exited early")
	}
}

func TestRunMenuPRPipelineErrorStreamsHeader(t *testing.T) {
	consumer := helperPRPipeCommand(t, "switch-after-stdin")
	choice, err := runMenuPRPipeline(context.Background(), consumer, "kachick/dotfiles", func(context.Context) ([]byte, error) {
		return nil, errors.New("gh auth required")
	})
	if err != nil {
		t.Fatalf("runMenuPRPipeline() failed: %v", err)
	}
	if choice.Key != "ctrl-w" {
		t.Errorf("choice.Key = %q, want ctrl-w", choice.Key)
	}
}

func TestRunGHPRListContextZeroPRStderrFallback(t *testing.T) {
	binDir := t.TempDir()
	fakeGH := binDir + "/gh"
	script := "#!/bin/sh\necho 'no open pull requests in kachick/dotfiles' >&2\nexit 0\n"
	if err := os.WriteFile(fakeGH, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	out, err := runGHPRListContext(context.Background(), "", "kachick/dotfiles")
	if err != nil {
		t.Fatalf("runGHPRListContext failed: %v", err)
	}
	if !bytes.Contains(out, []byte("no open pull requests in kachick/dotfiles")) {
		t.Errorf("output = %q, want stderr notice fallback", string(out))
	}
	if strings.Count(string(out), "\n") > menuPRHeaderLines {
		t.Errorf("output exceeds header lines (%d): %q", menuPRHeaderLines, string(out))
	}
}

func TestRunGHPRListContextCancelWithGrandchildHoldingPipes(t *testing.T) {
	binDir := t.TempDir()
	fakeGH := binDir + "/gh"
	script := "#!/bin/sh\nsleep 10 &\nwait\n"
	if err := os.WriteFile(fakeGH, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := runGHPRListContext(ctx, "", "kachick/dotfiles")
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error after context cancellation")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("runGHPRListContext blocked on orphaned child process holding pipes after cancel")
	}
}

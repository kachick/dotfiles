package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/kachick/dotfiles/internal/runner"
)

func TestRunVerifyList(t *testing.T) {
	var stdout bytes.Buffer
	e := env{
		stdout: &stdout,
		getenv: func(string) string { return "" },
	}

	if err := run([]string{"ci-dev", "--list"}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	out := stdout.String()
	for _, want := range []string{"go", "lint-all", "home-session-vars", "shell-delegation"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected --list output to contain %q, got:\n%s", want, out)
		}
	}
}

func TestRunVerifySingleTaskFilter(t *testing.T) {
	var called []runner.Commands
	var gotSummaryPath string
	e := env{
		stdout: &bytes.Buffer{},
		getenv: func(key string) string {
			if key == "GITHUB_STEP_SUMMARY" {
				return "/tmp/summary.md"
			}
			return ""
		},
		runParallel: func(cmds runner.Commands, opts runner.ParallelOptions) error {
			called = append(called, cmds)
			gotSummaryPath = opts.StepSummaryPath
			return nil
		},
	}

	if err := run([]string{"test", "shell-delegation"}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(called) != 1 {
		t.Fatalf("expected 1 runParallel call, got %d", len(called))
	}
	if len(called[0]) != 1 || called[0][0].Name != "shell-delegation" {
		t.Errorf("unexpected commands: %+v", called[0])
	}
	if gotSummaryPath != "/tmp/summary.md" {
		t.Errorf("expected StepSummaryPath /tmp/summary.md, got %q", gotSummaryPath)
	}
}

func TestRunVerifyFullTestRunsApplyDryRunLast(t *testing.T) {
	var calls []runner.Commands
	e := env{
		stdout: &bytes.Buffer{},
		getenv: func(string) string { return "" },
		runParallel: func(cmds runner.Commands, _ runner.ParallelOptions) error {
			calls = append(calls, cmds)
			return nil
		},
	}

	if err := run([]string{"test"}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(calls) != 2 {
		t.Fatalf("expected 2 phases (parallel tests + apply-dry-run), got %d", len(calls))
	}
	if len(calls[1]) != 1 || calls[1][0].Name != "apply-dry-run" {
		t.Errorf("expected final phase to be apply-dry-run, got %+v", calls[1])
	}
}

func TestRunVerifyUnknownTaskReturnsError(t *testing.T) {
	e := env{
		stdout: &bytes.Buffer{},
		getenv: func(string) string { return "" },
	}

	err := run([]string{"ci-dev", "nonexistent"}, e)
	if err == nil {
		t.Fatal("expected error for unknown task, got nil")
	}
	if !strings.Contains(err.Error(), "nonexistent") {
		t.Errorf("expected error to mention unknown task name, got: %v", err)
	}
}

func TestRunVerifySelectWithFzf(t *testing.T) {
	var called []runner.Commands
	var gotOpts fzfOptions
	e := env{
		stdout:     &bytes.Buffer{},
		getenv:     func(string) string { return "" },
		isTerminal: func() bool { return true },
		selectItemWithOptions: func(items []string, opts fzfOptions) (string, error) {
			gotOpts = opts
			for _, item := range items {
				if strings.HasPrefix(item, "sample-nixos") {
					return item, nil
				}
			}
			return "", errors.New("sample-nixos not found in items")
		},
		runParallel: func(cmds runner.Commands, _ runner.ParallelOptions) error {
			called = append(called, cmds)
			return nil
		},
	}

	if err := run([]string{"test", "--select"}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotOpts.nth != "1" {
		t.Errorf("expected fzf nth=1 to match task names only, got %q", gotOpts.nth)
	}
	if len(called) != 1 || len(called[0]) != 1 || called[0][0].Name != "sample-nixos" {
		t.Errorf("expected sample-nixos to run, got %+v", called)
	}
}

func TestRunVerifySelectCanceledReturnsNil(t *testing.T) {
	ran := false
	e := env{
		stdout:     &bytes.Buffer{},
		getenv:     func(string) string { return "" },
		isTerminal: func() bool { return true },
		selectItem: func([]string, string, string) (string, error) {
			return "", errSelectionCanceled
		},
		runParallel: func(runner.Commands, runner.ParallelOptions) error {
			ran = true
			return nil
		},
	}

	if err := run([]string{"test", "--select"}, e); err != nil {
		t.Fatalf("expected nil on canceled selection, got %v", err)
	}
	if ran {
		t.Error("expected no task to run after canceled selection")
	}
}

package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kachick/dotfiles/internal/runner"
)

func TestRunTUIRunsSelectedTest(t *testing.T) {
	var called []runner.Commands
	var gotOpts fzfOptions
	e := env{
		stdout:     &bytes.Buffer{},
		getenv:     func(string) string { return "" },
		isTerminal: func() bool { return true },
		selectItemWithOptions: func(items []string, opts fzfOptions) (string, error) {
			gotOpts = opts
			for _, item := range items {
				if strings.HasPrefix(item, "test:home-session-vars") {
					return item, nil
				}
			}
			return "", errors.New("test:home-session-vars not found")
		},
		runParallel: func(cmds runner.Commands, _ runner.ParallelOptions) error {
			called = append(called, cmds)
			return nil
		},
	}

	if err := run([]string{"tui"}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotOpts.nth != "1" {
		t.Errorf("expected fzf nth=1 to match task names only, got %q", gotOpts.nth)
	}
	if len(called) != 1 || len(called[0]) != 1 || called[0][0].Name != "home-session-vars" {
		t.Errorf("expected home-session-vars test to run, got %+v", called)
	}
}

func TestRunTUIRunsContainerTask(t *testing.T) {
	var gotCmd []string
	e := env{
		stdout:     &bytes.Buffer{},
		getenv:     func(string) string { return "" },
		isTerminal: func() bool { return true },
		selectItem: func(items []string, prompt, header string) (string, error) {
			for _, item := range items {
				if strings.HasPrefix(item, "container:test") {
					return item, nil
				}
			}
			return "", errors.New("container:test not found")
		},
		runCmd: func(name string, args ...string) error {
			gotCmd = append([]string{name}, args...)
			return nil
		},
	}

	if err := run([]string{"tui"}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"task", "container:test"}
	if !slices.Equal(gotCmd, want) {
		t.Errorf("expected %v, got %v", want, gotCmd)
	}
}

func TestRunTUIRejectsNonTerminal(t *testing.T) {
	e := env{
		isTerminal: func() bool { return false },
	}
	if err := run([]string{"tui"}, e); err == nil {
		t.Fatal("expected error in non-terminal environment, got nil")
	}
}

func TestRunTUICanceledReturnsNil(t *testing.T) {
	e := env{
		isTerminal: func() bool { return true },
		selectItem: func([]string, string, string) (string, error) {
			return "", errSelectionCanceled
		},
	}
	if err := run([]string{"tui"}, e); err != nil {
		t.Fatalf("expected nil on cancel, got %v", err)
	}
}

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/kachick/dotfiles/internal/runner"
)

type verifyTask struct {
	name string
	desc string
	cmd  runner.Cmd
}

type verifySuite struct {
	name     string
	parallel []verifyTask
	final    *verifyTask
}

func allVerifyTasks() map[string]verifyTask {
	list := []verifyTask{
		{
			name: "go",
			desc: "Run Go unit tests",
			cmd:  runner.Cmd{Name: "go", Path: "go", Args: []string{"test", "./..."}},
		},
		{
			name: "lint-all",
			desc: "Run all linters including heavy checks",
			cmd:  runner.Cmd{Name: "lint-all", Path: "./dist/lint", Args: []string{"-all"}},
		},
		{
			name: "home-session-vars",
			desc: "Verify non-NixOS Home Manager session variables in sandbox",
			cmd:  runner.Cmd{Name: "home-session-vars", Path: "nix-build", Args: []string{"scripts/test-home-session-vars.nix", "--no-out-link"}},
		},
		{
			name: "shell-delegation",
			desc: "Verify bash to zsh delegation in sandbox E2E tests",
			cmd:  runner.Cmd{Name: "shell-delegation", Path: "nix-build", Args: []string{"scripts/test-shell-delegation.nix", "--no-out-link"}},
		},
		{
			name: "sample-nixos",
			desc: "Verify the sample NixOS configuration template",
			cmd:  runner.Cmd{Name: "sample-nixos", Path: "./dist/dot-task", Args: []string{"check-sample-nixos"}},
		},
		{
			name: "check-nixos",
			desc: "Dry-run all NixOS configurations in this repository",
			cmd:  runner.Cmd{Name: "check-nixos", Path: "./dist/dot-task", Args: []string{"check-nixos"}},
		},
		{
			name: "sync-workflows",
			desc: "Check that workflow files match pkgs/list.json",
			cmd:  runner.Cmd{Name: "sync-workflows", Path: "go", Args: []string{"run", "./cmd/ci-build", "sync-workflows", "--check"}},
		},
		{
			name: "apply-dry-run",
			desc: "Dry-run NixOS or home-manager apply for current host",
			cmd:  runner.Cmd{Name: "apply-dry-run", Path: "./dist/dot-task", Args: []string{"apply", "--dry-run"}},
		},
	}

	tasks := make(map[string]verifyTask, len(list))
	for _, t := range list {
		tasks[t.name] = t
	}
	return tasks
}

func suiteFor(name string) verifySuite {
	t := allVerifyTasks()
	applyDryRun := t["apply-dry-run"]

	switch name {
	case "test":
		return verifySuite{
			name: "test",
			parallel: []verifyTask{
				t["go"],
				t["sample-nixos"],
				t["check-nixos"],
				t["home-session-vars"],
				t["shell-delegation"],
			},
			final: &applyDryRun,
		}
	case "check":
		return verifySuite{
			name: "check",
			parallel: []verifyTask{
				t["go"],
				t["sample-nixos"],
				t["check-nixos"],
				t["home-session-vars"],
				t["shell-delegation"],
				t["lint-all"],
				t["sync-workflows"],
			},
			final: &applyDryRun,
		}
	case "ci-dev":
		// Excludes sample-nixos (run in nixos job) and apply-dry-run (needs home-manager).
		return verifySuite{
			name: "ci-dev",
			parallel: []verifyTask{
				t["go"],
				t["lint-all"],
				t["home-session-vars"],
				t["shell-delegation"],
			},
		}
	default:
		return verifySuite{name: name}
	}
}

func (s verifySuite) allTasks() []verifyTask {
	tasks := make([]verifyTask, 0, len(s.parallel)+1)
	tasks = append(tasks, s.parallel...)
	if s.final != nil {
		tasks = append(tasks, *s.final)
	}
	return tasks
}

func (s verifySuite) findTask(name string) (verifyTask, bool) {
	for _, t := range s.allTasks() {
		if t.name == name {
			return t, true
		}
	}
	return verifyTask{}, false
}

func (s verifySuite) taskNames() []string {
	tasks := s.allTasks()
	names := make([]string, len(tasks))
	for i, t := range tasks {
		names[i] = t.name
	}
	return names
}

func runTest(args []string, e env) error {
	return runVerifySuite(suiteFor("test"), args, e)
}

func runCheck(args []string, e env) error {
	return runVerifySuite(suiteFor("check"), args, e)
}

func runCIDev(args []string, e env) error {
	return runVerifySuite(suiteFor("ci-dev"), args, e)
}

func runVerifySuite(suite verifySuite, args []string, e env) error {
	fs := flag.NewFlagSet(suite.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listFlag := fs.Bool("list", false, "list available tasks")
	selectFlag := fs.Bool("select", false, "select a task interactively with fzf")
	interactiveFlag := fs.Bool("i", false, "shorthand for --select")

	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("usage: dot-task %s [--list|--select|-i] [task...]", suite.name)
	}

	if *listFlag {
		for _, t := range suite.allTasks() {
			fmt.Fprintf(e.stdout, "%-20s %s\n", t.name, t.desc)
		}
		return nil
	}

	selectedNames := fs.Args()
	if *selectFlag || *interactiveFlag {
		if len(selectedNames) > 0 {
			return fmt.Errorf("--select cannot be combined with explicit task names")
		}
		if e.isTerminal != nil && !e.isTerminal() {
			return fmt.Errorf("--select requires an interactive terminal")
		}
		picked, err := selectVerifyTask(suite, e)
		if errors.Is(err, errSelectionCanceled) {
			return nil
		}
		if err != nil {
			return err
		}
		selectedNames = []string{picked}
	}

	var cmds runner.Commands
	runFinal := false
	if len(selectedNames) == 0 {
		for _, t := range suite.parallel {
			cmds = append(cmds, t.cmd)
		}
		runFinal = suite.final != nil
	} else {
		for _, name := range selectedNames {
			t, ok := suite.findTask(name)
			if !ok {
				return fmt.Errorf("unknown %s task %q (available: %s)", suite.name, name, strings.Join(suite.taskNames(), ", "))
			}
			cmds = append(cmds, t.cmd)
		}
	}

	opts := runner.ParallelOptions{
		Stream:          e.stdout,
		Summary:         e.stdout,
		StepSummaryPath: e.getenv("GITHUB_STEP_SUMMARY"),
		Title:           suite.name,
	}

	if len(cmds) > 0 {
		if err := e.runParallel(cmds, opts); err != nil {
			return err
		}
	}

	if runFinal {
		return e.runParallel(runner.Commands{suite.final.cmd}, opts)
	}
	return nil
}

func selectVerifyTask(suite verifySuite, e env) (string, error) {
	tasks := suite.allTasks()
	items := make([]string, len(tasks))
	for i, t := range tasks {
		items[i] = fmt.Sprintf("%-20s %s", t.name, t.desc)
	}

	opts := fzfOptions{
		prompt: suite.name + "> ",
		header: "Select a task to run",
		nth:    "1",
	}
	var (
		choice string
		err    error
	)
	if e.selectItemWithOptions != nil {
		choice, err = e.selectItemWithOptions(items, opts)
	} else {
		choice, err = e.selectItem(items, opts.prompt, opts.header)
	}
	if err != nil {
		return "", err
	}
	fields := strings.Fields(choice)
	if len(fields) == 0 {
		return "", errSelectionCanceled
	}
	return fields[0], nil
}

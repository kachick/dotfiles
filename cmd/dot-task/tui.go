package main

import (
	"errors"
	"fmt"
	"strings"
)

type tuiEntry struct {
	label string
	desc  string
	exec  func(env) error
}

func tuiEntries() []tuiEntry {
	entries := []tuiEntry{
		{
			label: "test",
			desc:  "Run all tests",
			exec:  func(e env) error { return runTest(nil, e) },
		},
	}

	for _, t := range suiteFor("test").allTasks() {
		name := t.name
		entries = append(entries, tuiEntry{
			label: "test:" + name,
			desc:  t.desc,
			exec:  func(e env) error { return runTest([]string{name}, e) },
		})
	}

	entries = append(entries,
		tuiEntry{
			label: "lint",
			desc:  "Run fast linters",
			exec:  func(e env) error { return e.runCmd("task", "lint") },
		},
		tuiEntry{
			label: "lint-all",
			desc:  "Run all linters including heavy checks",
			exec:  func(e env) error { return e.runCmd("task", "lint", "--", "--all") },
		},
		tuiEntry{
			label: "fmt",
			desc:  "Format files with dprint",
			exec:  func(e env) error { return e.runCmd("task", "fmt") },
		},
		tuiEntry{
			label: "check",
			desc:  "Run full local verification",
			exec:  func(e env) error { return runCheck(nil, e) },
		},
		tuiEntry{
			label: "ci:dev",
			desc:  "Run CI devShell verification suite",
			exec:  func(e env) error { return runCIDev(nil, e) },
		},
		tuiEntry{
			label: "ci:sync-workflows",
			desc:  "Synchronize workflow files with pkgs/list.json",
			exec:  func(e env) error { return e.runCmd("task", "ci:sync-workflows") },
		},
		tuiEntry{
			label: "apply",
			desc:  "Rebuild NixOS or home-manager",
			exec:  func(e env) error { return runApply(nil, e) },
		},
		tuiEntry{
			label: "diff",
			desc:  "Show closure diff against current NixOS or home-manager profile",
			exec:  func(e env) error { return runDiff(nil, e) },
		},
		tuiEntry{
			label: "apply:nixos",
			desc:  "Enable NixOS config for current device",
			exec:  func(e env) error { return runNixos(nil, e) },
		},
		tuiEntry{
			label: "apply:hm",
			desc:  "Enable home-manager config for current user and device",
			exec:  func(e env) error { return runHomeManager(nil, e) },
		},
		tuiEntry{
			label: "nixos:iso",
			desc:  "Build installer ISO locally and copy to loopboot-usb",
			exec:  func(e env) error { return e.runCmd("task", "nixos:iso") },
		},
		tuiEntry{
			label: "update",
			desc:  "Bump dependencies",
			exec:  func(e env) error { return runUpdate(nil, e) },
		},
		tuiEntry{
			label: "container:build",
			desc:  "Build and stream-load the layered container image into podman",
			exec:  func(e env) error { return e.runCmd("task", "container:build") },
		},
		tuiEntry{
			label: "container:test",
			desc:  "Run container smoke tests against local or GHCR image",
			exec:  func(e env) error { return e.runCmd("task", "container:test") },
		},
		tuiEntry{
			label: "container:local",
			desc:  "Build if needed and run local container sandbox",
			exec:  func(e env) error { return e.runCmd("task", "container:local") },
		},
		tuiEntry{
			label: "container:ghcr",
			desc:  "Run GHCR container with fuzzy tag picker",
			exec:  func(e env) error { return runGHCR(nil, e) },
		},
	)
	return entries
}

func runTUI(args []string, e env) error {
	if len(args) > 0 {
		return errors.New("usage: task tui")
	}
	if e.isTerminal != nil && !e.isTerminal() {
		return errors.New("task tui requires an interactive terminal")
	}

	entries := tuiEntries()
	items := make([]string, len(entries))
	byLabel := make(map[string]tuiEntry, len(entries))
	for i, entry := range entries {
		items[i] = fmt.Sprintf("%-24s %s", entry.label, entry.desc)
		byLabel[entry.label] = entry
	}

	// Match only the task name so words in descriptions do not pull unrelated
	// tasks under the cursor.
	opts := fzfOptions{
		prompt: "task> ",
		header: "Select a task or test to run",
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
	if errors.Is(err, errSelectionCanceled) {
		return nil
	}
	if err != nil {
		return err
	}

	fields := strings.Fields(choice)
	if len(fields) == 0 {
		return nil
	}
	entry, ok := byLabel[fields[0]]
	if !ok {
		return fmt.Errorf("unknown selection %q", fields[0])
	}
	return entry.exec(e)
}

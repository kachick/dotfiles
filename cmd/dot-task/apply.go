package main

import (
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
)

const nixosMarkerPath = "/etc/NIXOS"

func parseApplyFlags(name string, args []string) (dryRun, ifMatched bool, err error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dryRunFlag := fs.Bool("dry-run", false, "Run without activating changes")
	ifMatchedFlag := fs.Bool("if-matched", false, "Skip if current host is not defined in this flake")
	if err := fs.Parse(args); err != nil {
		return false, false, fmt.Errorf("usage: dot-task %s [--dry-run] [--if-matched]", name)
	}
	if fs.NArg() > 0 {
		return false, false, fmt.Errorf("usage: dot-task %s [--dry-run] [--if-matched]", name)
	}
	return *dryRunFlag, *ifMatchedFlag, nil
}

func runApply(args []string, e env) error {
	dryRun, ifMatched, err := parseApplyFlags("apply", args)
	if err != nil {
		return err
	}
	if e.fileExists(nixosMarkerPath) {
		return executeNixos(dryRun, ifMatched, e)
	}
	return executeHomeManager(dryRun, ifMatched, e)
}

func runNixos(args []string, e env) error {
	dryRun, ifMatched, err := parseApplyFlags("nixos", args)
	if err != nil {
		return err
	}
	return executeNixos(dryRun, ifMatched, e)
}

func executeNixos(dryRun, ifMatched bool, e env) error {
	available, err := listFlakeAttrs("nixosConfigurations", e)
	if err != nil {
		return err
	}

	host, _ := e.hostname()
	if ifMatched && (host == "" || !slices.Contains(available, host)) {
		if e.stdout != nil {
			fmt.Fprintf(e.stdout, "Skipping nixos apply: host %q is not defined in this flake\n", host)
		}
		return nil
	}
	target, err := resolveFlakeTarget("nixosConfigurations", host, available, "nixos> ", e)
	if err != nil {
		if errors.Is(err, errSelectionCanceled) {
			return nil
		}
		return err
	}

	if dryRun {
		// Prefer "build" rather than "test" and "dry-reactivate" for speed and not requiring root permissions.
		if err := e.runCmd("nixos-rebuild", "build", "--flake", ".#"+target, "--show-trace"); err != nil {
			return err
		}
		if e.fileExists(nixosCurrentSystemPath) && e.fileExists("result") {
			return runIetsDiff(e, "--closure", nixosCurrentSystemPath, "result")
		}
		return nil
	}
	return e.runCmd("sudo", "nixos-rebuild", "switch", "--flake", ".#"+target, "--show-trace")
}

func runCheckNixos(args []string, e env) error {
	if len(args) > 0 {
		return errors.New("usage: dot-task check-nixos")
	}

	hosts, err := listFlakeAttrs("nixosConfigurations", e)
	if err != nil {
		return err
	}
	if len(hosts) == 0 {
		return errors.New("no entries found in flake nixosConfigurations")
	}

	cmdArgs := make([]string, 0, len(hosts)+2)
	cmdArgs = append(cmdArgs, "build", "--dry-run")
	for _, host := range hosts {
		cmdArgs = append(cmdArgs, ".#nixosConfigurations."+host+".config.system.build.toplevel")
	}
	return e.runCmd("nix", cmdArgs...)
}

func runHomeManager(args []string, e env) error {
	dryRun, ifMatched, err := parseApplyFlags("home-manager", args)
	if err != nil {
		return err
	}
	return executeHomeManager(dryRun, ifMatched, e)
}

func executeHomeManager(dryRun, ifMatched bool, e env) error {
	available, err := listFlakeAttrs("homeConfigurations", e)
	if err != nil {
		return err
	}

	user := e.getenv("USER")
	host, _ := e.hostname()
	candidate := ""
	if user != "" && host != "" {
		candidate = user + "@" + host
	}

	if ifMatched && (candidate == "" || !slices.Contains(available, candidate)) {
		if e.stdout != nil {
			fmt.Fprintf(e.stdout, "Skipping home-manager apply: target %q is not defined in this flake\n", candidate)
		}
		return nil
	}

	target, err := resolveFlakeTarget("homeConfigurations", candidate, available, "home-manager> ", e)
	if err != nil {
		if errors.Is(err, errSelectionCanceled) {
			return nil
		}
		return err
	}

	if dryRun {
		// -n = dry-run
		return e.runCmd("nix", "run", ".#home-manager", "--", "switch", "-n", "-b", "backup", "--show-trace", "--flake", ".#"+target)
	}
	return e.runCmd("nix", "run", ".#home-manager", "--", "switch", "-b", "backup", "--show-trace", "--flake", ".#"+target)
}

func listFlakeAttrs(attr string, e env) ([]string, error) {
	out, err := e.cmdOutput("nix", "eval", "--json", ".#"+attr, "--apply", "builtins.attrNames")
	if err != nil {
		return nil, fmt.Errorf("listing %s from flake: %w", attr, err)
	}

	var names []string
	if err := json.Unmarshal(out, &names); err != nil {
		return nil, fmt.Errorf("parsing %s names: %w", attr, err)
	}
	slices.Sort(names)
	return names, nil
}

func resolveFlakeTarget(attr, candidate string, available []string, prompt string, e env) (string, error) {
	if len(available) == 0 {
		return "", fmt.Errorf("no entries found in flake %s", attr)
	}

	if candidate != "" && slices.Contains(available, candidate) {
		return candidate, nil
	}

	if !e.isTerminal() {
		return "", fmt.Errorf("could not auto-detect %s target (candidate %q) in non-interactive shell; available: %s", attr, candidate, strings.Join(available, ", "))
	}

	header := fmt.Sprintf("Select %s target:", attr)
	if candidate != "" {
		header = fmt.Sprintf("%q not found in %s. Select target:", candidate, attr)
	}
	return e.selectItem(available, prompt, header)
}

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

const nixosCurrentSystemPath = "/run/current-system"

type exitCoder interface {
	ExitCode() int
}

// runIetsDiff runs `iets diff` and treats exit code 1 as success because
// `iets diff` follows diff(1): 0 = equal, 1 = differs, 2 = error.
func runIetsDiff(e env, args ...string) error {
	cmdArgs := append([]string{"diff"}, args...)
	err := e.runCmd("iets", cmdArgs...)
	if err == nil {
		return nil
	}
	var ec exitCoder
	if errors.As(err, &ec) && ec.ExitCode() == 1 {
		return nil
	}
	return err
}

func runDiff(args []string, e env) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	closureFlag := fs.Bool("closure", false, "Compare output closures instead of derivations when two targets are given")
	if err := fs.Parse(args); err != nil {
		return errors.New("usage: dot-task diff [--closure] [targetA targetB]")
	}

	pos := fs.Args()
	switch len(pos) {
	case 0:
		if e.fileExists(nixosMarkerPath) {
			return diffCurrentNixos(e)
		}
		return diffCurrentHomeManager(e)
	case 2:
		diffArgs := make([]string, 0, 3)
		if *closureFlag {
			diffArgs = append(diffArgs, "--closure")
		}
		diffArgs = append(diffArgs, pos[0], pos[1])
		return runIetsDiff(e, diffArgs...)
	default:
		return errors.New("usage: dot-task diff [--closure] [targetA targetB]")
	}
}

func diffCurrentNixos(e env) error {
	if !e.fileExists(nixosCurrentSystemPath) {
		return fmt.Errorf("current NixOS system not found at %s", nixosCurrentSystemPath)
	}

	available, err := listFlakeAttrs("nixosConfigurations", e)
	if err != nil {
		return err
	}

	host, _ := e.hostname()
	target, err := resolveFlakeTarget("nixosConfigurations", host, available, "nixos> ", e)
	if err != nil {
		if errors.Is(err, errSelectionCanceled) {
			return nil
		}
		return err
	}

	outPath, err := buildStorePath(".#nixosConfigurations."+target+".config.system.build.toplevel", e)
	if err != nil {
		return err
	}
	return runIetsDiff(e, "--closure", nixosCurrentSystemPath, outPath)
}

func diffCurrentHomeManager(e env) error {
	profilePath, err := homeManagerProfilePath(e)
	if err != nil {
		return err
	}
	if !e.fileExists(profilePath) {
		return fmt.Errorf("current Home Manager profile not found at %s", profilePath)
	}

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

	target, err := resolveFlakeTarget("homeConfigurations", candidate, available, "home-manager> ", e)
	if err != nil {
		if errors.Is(err, errSelectionCanceled) {
			return nil
		}
		return err
	}

	outPath, err := buildStorePath(".#homeConfigurations."+target+".activationPackage", e)
	if err != nil {
		return err
	}
	return runIetsDiff(e, "--closure", profilePath, outPath)
}

func homeManagerProfilePath(e env) (string, error) {
	if stateHome := e.getenv("XDG_STATE_HOME"); stateHome != "" {
		return filepath.Join(stateHome, "nix", "profiles", "home-manager"), nil
	}
	home := e.getenv("HOME")
	if home == "" {
		return "", errors.New("HOME is not set; cannot locate Home Manager profile")
	}
	return filepath.Join(home, ".local", "state", "nix", "profiles", "home-manager"), nil
}

func buildStorePath(attr string, e env) (string, error) {
	out, err := e.cmdOutput("iets", "build", "--builder", "daemon", attr)
	if err != nil {
		return "", fmt.Errorf("building %s: %w", attr, err)
	}
	paths := strings.Fields(string(out))
	if len(paths) == 0 {
		return "", fmt.Errorf("iets build returned no output path for %s", attr)
	}
	return paths[0], nil
}

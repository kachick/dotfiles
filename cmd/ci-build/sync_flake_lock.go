package main

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

type syncFlakeLockEnv struct {
	stdout    io.Writer
	cmdOutput func(name string, args ...string) ([]byte, error)
	runCmd    func(name string, args ...string) error
	cmdExitOK func(name string, args ...string) bool
}

func defaultSyncFlakeLockEnv() syncFlakeLockEnv {
	return syncFlakeLockEnv{
		stdout: os.Stdout,
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			cmd := exec.Command(name, args...)
			cmd.Stderr = os.Stderr
			return cmd.Output()
		},
		runCmd: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			return cmd.Run()
		},
		cmdExitOK: func(name string, args ...string) bool {
			return exec.Command(name, args...).Run() == nil
		},
	}
}

func filterBotFlakePRBranches(prListJSON []byte) ([]string, error) {
	var prs []struct {
		HeadRefName string `json:"headRefName"`
		Author      struct {
			Login string `json:"login"`
		} `json:"author"`
		Files []struct {
			Path string `json:"path"`
		} `json:"files"`
	}
	if err := json.Unmarshal(prListJSON, &prs); err != nil {
		return nil, fmt.Errorf("parsing gh pr list JSON: %w", err)
	}

	var branches []string
	for _, pr := range prs {
		if pr.Author.Login != "app/dependabot" && pr.Author.Login != "app/renovate" {
			continue
		}
		touchesFlake := false
		for _, f := range pr.Files {
			if f.Path == "flake.nix" {
				touchesFlake = true
				break
			}
		}
		if touchesFlake && pr.HeadRefName != "" {
			branches = append(branches, pr.HeadRefName)
		}
	}
	return branches, nil
}

func runSyncFlakeLock(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("sync-flake-lock does not accept arguments")
	}
	return syncFlakeLock(defaultSyncFlakeLockEnv())
}

func syncFlakeLock(e syncFlakeLockEnv) error {
	prJSON, err := e.cmdOutput("gh", "pr", "list", "--state", "open", "--json", "headRefName,author,files")
	if err != nil {
		return fmt.Errorf("listing open PRs: %w", err)
	}
	branches, err := filterBotFlakePRBranches(prJSON)
	if err != nil {
		return err
	}
	if len(branches) == 0 {
		fmt.Fprintln(e.stdout, "No open bot flake.nix PRs found")
		return nil
	}

	for _, branch := range branches {
		fmt.Fprintf(e.stdout, "Checking %s...\n", branch)
		if err := e.runCmd("git", "fetch", "origin", branch); err != nil {
			return err
		}
		if err := e.runCmd("git", "checkout", "-B", branch, "origin/"+branch); err != nil {
			return err
		}
		if err := e.runCmd("git", "reset", "--hard", "HEAD"); err != nil {
			return err
		}
		if err := e.runCmd("git", "clean", "-fd"); err != nil {
			return err
		}

		subjectBytes, err := e.cmdOutput("git", "log", "-1", "--format=%s")
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(subjectBytes)) == "Sync flake.lock" {
			fmt.Fprintf(e.stdout, "Branch %s is already synced\n", branch)
			continue
		}

		// Lock first so new transitive inputs appear in the lockfile,
		// then let dedup-flake-inputs follow, format, and relock.
		if err := e.runCmd("nix", "flake", "lock"); err != nil {
			return err
		}
		if err := e.runCmd("nix", "run", ".#dedup-flake-inputs"); err != nil {
			return err
		}

		if !e.cmdExitOK("git", "diff", "--exit-code", "flake.nix", "flake.lock") {
			fmt.Fprintf(e.stdout, "Pushing updated flake.nix and flake.lock for %s...\n", branch)
			if err := e.runCmd("git", "add", "flake.nix", "flake.lock"); err != nil {
				return err
			}
			if err := e.runCmd("git", "commit", "-m", "Sync flake.lock"); err != nil {
				return err
			}
			if err := e.runCmd("git", "push", "origin", branch); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(e.stdout, "No flake.lock changes needed for %s\n", branch)
		}
	}
	return nil
}

package main

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

type botPRSyncEnv struct {
	stdout    io.Writer
	cmdOutput func(name string, args ...string) ([]byte, error)
	runCmd    func(name string, args ...string) error
	cmdExitOK func(name string, args ...string) bool
}

func defaultBotPRSyncEnv() botPRSyncEnv {
	return botPRSyncEnv{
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

type botPRSyncSpec struct {
	label      string
	targetPath string
	commitMsg  string
	stagePaths []string
	syncBranch func() (bool, error)
}

func filterBotPRBranches(prListJSON []byte, targetPath string) ([]string, error) {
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
		touchesTarget := false
		for _, f := range pr.Files {
			if f.Path == targetPath {
				touchesTarget = true
				break
			}
		}
		if touchesTarget && pr.HeadRefName != "" {
			branches = append(branches, pr.HeadRefName)
		}
	}
	return branches, nil
}

func syncBotPRs(e botPRSyncEnv, spec botPRSyncSpec) error {
	prJSON, err := e.cmdOutput("gh", "pr", "list", "--state", "open", "--json", "headRefName,author,files")
	if err != nil {
		return fmt.Errorf("listing open PRs: %w", err)
	}
	branches, err := filterBotPRBranches(prJSON, spec.targetPath)
	if err != nil {
		return err
	}
	if len(branches) == 0 {
		fmt.Fprintf(e.stdout, "No open bot %s PRs found\n", spec.label)
		return nil
	}

	for _, branch := range branches {
		fmt.Fprintf(e.stdout, "Checking %s...\n", branch)
		if err := e.runCmd("git", "fetch", "origin", branch); err != nil {
			return err
		}
		if err := e.runCmd("git", "switch", "--force-create", branch, "origin/"+branch); err != nil {
			return err
		}
		if err := e.runCmd("git", "reset", "--hard", "HEAD"); err != nil {
			return err
		}
		if err := e.runCmd("git", "clean", "--force", "-d"); err != nil {
			return err
		}

		subjectBytes, err := e.cmdOutput("git", "log", "--max-count=1", "--format=%s")
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(subjectBytes)) == spec.commitMsg {
			fmt.Fprintf(e.stdout, "Branch %s is already synced\n", branch)
			continue
		}

		changed, err := spec.syncBranch()
		if err != nil {
			return err
		}
		diffArgs := append([]string{"diff", "--exit-code"}, spec.stagePaths...)
		if changed && !e.cmdExitOK("git", diffArgs...) {
			fmt.Fprintf(e.stdout, "Pushing updated %s for %s...\n", strings.Join(spec.stagePaths, ", "), branch)
			addArgs := append([]string{"add"}, spec.stagePaths...)
			if err := e.runCmd("git", addArgs...); err != nil {
				return err
			}
			if err := e.runCmd("git", "commit", "--message", spec.commitMsg); err != nil {
				return err
			}
			if err := e.runCmd("git", "push", "origin", branch); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(e.stdout, "No %s changes needed for %s\n", spec.label, branch)
		}
	}
	return nil
}

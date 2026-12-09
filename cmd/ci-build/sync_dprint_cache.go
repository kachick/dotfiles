package main

import (
	"bytes"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

const (
	dprintGlobalConfigPath     = "config/dprint/dprint.jsonc"
	dprintCachePackagePath     = "pkgs/by-name/dp/dprint-global-plugin-cache/package.nix"
	dprintCacheFlakeAttr       = ".#dprint-global-plugin-cache"
	dprintCacheOfflineTestAttr = ".#dprint-global-plugin-cache.passthru.tests.offline-format"
	syncDprintCacheCommitMsg   = "Sync dprint plugin cache hash"
)

var (
	nixGotSRIHashRe  = regexp.MustCompile(`got:\s+(sha256-[A-Za-z0-9+/=]+)`)
	outputHashLineRe = regexp.MustCompile(`(?m)^([ \t]*outputHash\s*=\s*)(?:"[^"]*"|lib\.fakeHash)(;[ \t]*)$`)
)

type syncDprintCacheEnv struct {
	stdout         io.Writer
	cmdOutput      func(name string, args ...string) ([]byte, error)
	combinedOutput func(name string, args ...string) ([]byte, error)
	runCmd         func(name string, args ...string) error
	cmdExitOK      func(name string, args ...string) bool
	readFile       func(name string) ([]byte, error)
	writeFile      func(name string, data []byte, perm os.FileMode) error
}

func defaultSyncDprintCacheEnv() syncDprintCacheEnv {
	return syncDprintCacheEnv{
		stdout: os.Stdout,
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			cmd := exec.Command(name, args...)
			cmd.Stderr = os.Stderr
			return cmd.Output()
		},
		combinedOutput: func(name string, args ...string) ([]byte, error) {
			var buf bytes.Buffer
			cmd := exec.Command(name, args...)
			cmd.Stdout = io.MultiWriter(os.Stdout, &buf)
			cmd.Stderr = io.MultiWriter(os.Stderr, &buf)
			err := cmd.Run()
			return buf.Bytes(), err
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
		readFile:  os.ReadFile,
		writeFile: os.WriteFile,
	}
}

func filterBotDprintPRBranches(prListJSON []byte) ([]string, error) {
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
		touchesGlobalDprint := false
		for _, f := range pr.Files {
			if f.Path == dprintGlobalConfigPath {
				touchesGlobalDprint = true
				break
			}
		}
		if touchesGlobalDprint && pr.HeadRefName != "" {
			branches = append(branches, pr.HeadRefName)
		}
	}
	return branches, nil
}

func extractGotSRIHash(output string) (string, bool) {
	matches := nixGotSRIHashRe.FindStringSubmatch(output)
	if len(matches) < 2 {
		return "", false
	}
	return matches[1], true
}

func replaceOutputHash(content, newHash string) (string, error) {
	matches := outputHashLineRe.FindAllStringIndex(content, -1)
	if len(matches) != 1 {
		return "", fmt.Errorf("expected exactly 1 outputHash assignment in %s, found %d", dprintCachePackagePath, len(matches))
	}
	return outputHashLineRe.ReplaceAllString(content, `${1}"`+newHash+`"${2}`), nil
}

func updateDprintCacheHashLocal(e syncDprintCacheEnv) (bool, error) {
	out, err := e.combinedOutput("nix", "build", "--no-link", "--no-update-lock-file", dprintCacheFlakeAttr)
	if err == nil {
		return false, nil
	}

	newHash, ok := extractGotSRIHash(string(out))
	if !ok {
		return false, fmt.Errorf("nix build %s failed without a hash mismatch: %w", dprintCacheFlakeAttr, err)
	}

	origBytes, err := e.readFile(dprintCachePackagePath)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", dprintCachePackagePath, err)
	}
	updated, err := replaceOutputHash(string(origBytes), newHash)
	if err != nil {
		return false, err
	}
	if updated == string(origBytes) {
		return false, nil
	}

	if err := e.writeFile(dprintCachePackagePath, []byte(updated), 0o644); err != nil {
		return false, fmt.Errorf("writing %s: %w", dprintCachePackagePath, err)
	}

	if err := e.runCmd(
		"nix",
		"build",
		"--no-link",
		"--no-update-lock-file",
		dprintCacheFlakeAttr,
		dprintCacheOfflineTestAttr,
	); err != nil {
		return false, fmt.Errorf("verifying updated %s hash: %w", dprintCacheFlakeAttr, err)
	}

	return true, nil
}

func runSyncDprintCache(args []string) error {
	fs := flag.NewFlagSet("sync-dprint-cache", flag.ContinueOnError)
	local := fs.Bool("local", false, "Update the dprint plugin cache hash in the current working tree without touching PRs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("sync-dprint-cache does not accept positional arguments")
	}

	e := defaultSyncDprintCacheEnv()
	if *local {
		changed, err := updateDprintCacheHashLocal(e)
		if err != nil {
			return err
		}
		if changed {
			fmt.Fprintf(e.stdout, "Updated %s\n", dprintCachePackagePath)
		} else {
			fmt.Fprintf(e.stdout, "%s is already up to date\n", dprintCachePackagePath)
		}
		return nil
	}
	return syncDprintCache(e)
}

func syncDprintCache(e syncDprintCacheEnv) error {
	prJSON, err := e.cmdOutput("gh", "pr", "list", "--state", "open", "--json", "headRefName,author,files")
	if err != nil {
		return fmt.Errorf("listing open PRs: %w", err)
	}
	branches, err := filterBotDprintPRBranches(prJSON)
	if err != nil {
		return err
	}
	if len(branches) == 0 {
		fmt.Fprintln(e.stdout, "No open bot global dprint PRs found")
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
		if strings.TrimSpace(string(subjectBytes)) == syncDprintCacheCommitMsg {
			fmt.Fprintf(e.stdout, "Branch %s is already synced\n", branch)
			continue
		}

		changed, err := updateDprintCacheHashLocal(e)
		if err != nil {
			return err
		}
		if changed && !e.cmdExitOK("git", "diff", "--exit-code", dprintCachePackagePath) {
			fmt.Fprintf(e.stdout, "Pushing updated %s for %s...\n", dprintCachePackagePath, branch)
			if err := e.runCmd("git", "add", dprintCachePackagePath); err != nil {
				return err
			}
			if err := e.runCmd("git", "commit", "--message", syncDprintCacheCommitMsg); err != nil {
				return err
			}
			if err := e.runCmd("git", "push", "origin", branch); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(e.stdout, "No dprint plugin cache hash changes needed for %s\n", branch)
		}
	}
	return nil
}

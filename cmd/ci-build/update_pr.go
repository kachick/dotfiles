package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type updatePREnv struct {
	stdout             io.Writer
	cmdOutput          func(name string, args ...string) ([]byte, error)
	runCmd             func(name string, args ...string) error
	getenv             func(string) string
	randHex3           func() (string, error)
	now                func() time.Time
	packagesConfigPath string
}

func defaultUpdatePREnv() updatePREnv {
	return updatePREnv{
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
		getenv: os.Getenv,
		randHex3: func() (string, error) {
			var buf [3]byte
			if _, err := rand.Read(buf[:]); err != nil {
				return "", err
			}
			return hex.EncodeToString(buf[:]), nil
		},
		now: time.Now,
	}
}

func appendGitHubOutput(outputPath string, stdout io.Writer, kv ...string) error {
	var b strings.Builder
	for i := 0; i+1 < len(kv); i += 2 {
		if strings.ContainsAny(kv[i], "\r\n") || strings.ContainsAny(kv[i+1], "\r\n") {
			return fmt.Errorf("invalid multiline GITHUB_OUTPUT entry for %q", kv[i])
		}
		fmt.Fprintf(&b, "%s=%s\n", kv[i], kv[i+1])
	}
	text := b.String()
	if stdout != nil {
		_, _ = io.WriteString(stdout, text)
	}
	if outputPath == "" {
		return nil
	}
	f, err := os.OpenFile(outputPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("opening GITHUB_OUTPUT %s: %w", outputPath, err)
	}
	defer f.Close()
	_, err = f.WriteString(text)
	return err
}

var hex6Re = regexp.MustCompile(`^[0-9a-f]{6}$`)

type openPR struct {
	Number      int    `json:"number"`
	HeadRefName string `json:"headRefName"`
	Title       string `json:"title"`
	IsDraft     bool   `json:"isDraft"`
}

func matchExistingPR(prListJSON []byte, prefix string) (*openPR, error) {
	var prs []openPR
	if err := json.Unmarshal(prListJSON, &prs); err != nil {
		return nil, fmt.Errorf("parsing gh pr list JSON: %w", err)
	}
	for _, pr := range prs {
		name := pr.HeadRefName
		matched := name == prefix
		if !matched {
			if rest, ok := strings.CutPrefix(name, prefix+"-"); ok && hex6Re.MatchString(rest) {
				matched = true
			}
		}
		if matched {
			if pr.Number <= 0 {
				return nil, fmt.Errorf("matched open PR %q has invalid number %d", pr.HeadRefName, pr.Number)
			}
			matchedPR := pr
			return &matchedPR, nil
		}
	}
	return nil, nil
}

func runResolvePRBranch(args []string) error {
	return resolvePRBranch(args, defaultUpdatePREnv())
}

func resolvePRBranch(args []string, e updatePREnv) error {
	fs := flag.NewFlagSet("resolve-pr-branch", flag.ContinueOnError)
	prefix := fs.String("prefix", "", "PR branch prefix (defaults to PR_BRANCH_PREFIX)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p := *prefix
	if p == "" {
		p = e.getenv("PR_BRANCH_PREFIX")
	}
	if p == "" {
		return fmt.Errorf("--prefix or PR_BRANCH_PREFIX is required")
	}

	out, err := e.cmdOutput("gh", "pr", "list", "--author", "@me", "--state", "open", "--limit", "100", "--json", "number,headRefName,title,isDraft")
	if err != nil {
		return fmt.Errorf("listing open PRs: %w", err)
	}
	existing, err := matchExistingPR(out, p)
	if err != nil {
		return err
	}

	outputPath := e.getenv("GITHUB_OUTPUT")
	if existing != nil {
		return appendGitHubOutput(
			outputPath,
			e.stdout,
			"branch", existing.HeadRefName,
			"has_open_pr", "true",
			"pr_number", strconv.Itoa(existing.Number),
			"pr_title", existing.Title,
			"pr_is_draft", strconv.FormatBool(existing.IsDraft),
		)
	}

	suffix, err := e.randHex3()
	if err != nil {
		return fmt.Errorf("generating random branch suffix: %w", err)
	}
	return appendGitHubOutput(
		outputPath,
		e.stdout,
		"branch", p+"-"+suffix,
		"has_open_pr", "false",
		"pr_number", "",
		"pr_title", "",
		"pr_is_draft", "false",
	)
}

func runSyncPR(args []string) error {
	return syncPR(args, defaultUpdatePREnv())
}

func syncPR(args []string, e updatePREnv) error {
	fs := flag.NewFlagSet("sync-pr", flag.ContinueOnError)
	base := fs.String("base", "", "Base branch for new PRs (defaults to DEFAULT_BRANCH or main)")
	title := fs.String("title", "", "Desired PR title (defaults to PR_TITLE)")
	body := fs.String("body", "", "Body for PRs (defaults to PR_BODY)")
	bodyFile := fs.String("body-file", "", "Path to file containing PR body (defaults to PR_BODY_FILE)")
	prNumber := fs.String("pr-number", "", "Existing open PR number to update (defaults to PR_NUMBER)")
	currentTitle := fs.String("current-title", "", "Current title of the existing PR (defaults to PR_CURRENT_TITLE)")
	draftFlag := fs.String("draft", "", "Whether the PR should be in draft (true/false, defaults to PR_DRAFT)")
	currentDraftFlag := fs.String("current-is-draft", "", "Whether the existing PR is currently in draft (true/false, defaults to PR_CURRENT_IS_DRAFT)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	prTitle := *title
	if prTitle == "" {
		prTitle = e.getenv("PR_TITLE")
	}
	if prTitle == "" {
		return fmt.Errorf("--title or PR_TITLE is required")
	}

	prBody := *body
	bodyFilePath := *bodyFile
	if bodyFilePath == "" {
		bodyFilePath = e.getenv("PR_BODY_FILE")
	}
	if bodyFilePath != "" {
		data, err := os.ReadFile(bodyFilePath)
		if err != nil {
			return fmt.Errorf("reading PR body file %s: %w", bodyFilePath, err)
		}
		prBody = string(data)
	} else if prBody == "" {
		prBody = e.getenv("PR_BODY")
	}

	wantDraft := false
	draftStr := strings.TrimSpace(*draftFlag)
	if draftStr == "" {
		draftStr = strings.TrimSpace(e.getenv("PR_DRAFT"))
	}
	if draftStr != "" {
		var err error
		wantDraft, err = strconv.ParseBool(draftStr)
		if err != nil {
			return fmt.Errorf("invalid draft value %q: %w", draftStr, err)
		}
	}

	currentIsDraft := false
	curDraftStr := strings.TrimSpace(*currentDraftFlag)
	if curDraftStr == "" {
		curDraftStr = strings.TrimSpace(e.getenv("PR_CURRENT_IS_DRAFT"))
	}
	if curDraftStr != "" {
		var err error
		currentIsDraft, err = strconv.ParseBool(curDraftStr)
		if err != nil {
			return fmt.Errorf("invalid current-is-draft value %q: %w", curDraftStr, err)
		}
	}

	prNumStr := *prNumber
	if prNumStr == "" {
		prNumStr = e.getenv("PR_NUMBER")
	}

	if prNumStr == "" {
		baseBranch := *base
		if baseBranch == "" {
			baseBranch = e.getenv("DEFAULT_BRANCH")
			if baseBranch == "" {
				baseBranch = "main"
			}
		}
		if strings.HasPrefix(baseBranch, "-") {
			return fmt.Errorf("invalid base branch: %q", baseBranch)
		}
		if prBody == "" {
			return fmt.Errorf("--body, --body-file, PR_BODY, or PR_BODY_FILE is required when creating a PR")
		}
		createArgs := []string{"pr", "create", "--base", baseBranch, "--title", prTitle, "--body", prBody}
		if wantDraft {
			createArgs = append(createArgs, "--draft")
		}
		return e.runCmd("gh", createArgs...)
	}

	num, err := strconv.Atoi(prNumStr)
	if err != nil || num <= 0 || strconv.Itoa(num) != prNumStr {
		return fmt.Errorf("invalid PR number: %q", prNumStr)
	}

	curTitle := *currentTitle
	if curTitle == "" {
		curTitle = e.getenv("PR_CURRENT_TITLE")
	}

	needsEdit := curTitle != prTitle || (prBody != "" && currentIsDraft != wantDraft)
	needsReady := currentIsDraft && !wantDraft

	if !needsEdit && !needsReady {
		if e.stdout != nil {
			fmt.Fprintf(e.stdout, "PR #%d title is already up to date\n", num)
		}
		return nil
	}

	if needsEdit {
		editArgs := []string{"pr", "edit", prNumStr, "--title", prTitle}
		if prBody != "" {
			editArgs = append(editArgs, "--body", prBody)
		}
		if err := e.runCmd("gh", editArgs...); err != nil {
			return err
		}
	}

	if needsReady {
		if err := e.runCmd("gh", "pr", "ready", prNumStr); err != nil {
			return err
		}
	}

	return nil
}

func runCountCommits(args []string) error {
	return countCommits(args, defaultUpdatePREnv())
}

func countCommits(args []string, e updatePREnv) error {
	fs := flag.NewFlagSet("count-commits", flag.ContinueOnError)
	base := fs.String("base", "", "Base git ref (defaults to origin/$DEFAULT_BRANCH)")
	remoteBranch := fs.String("remote-branch", "", "Existing remote PR branch ref to compare tree and draft state against")
	if err := fs.Parse(args); err != nil {
		return err
	}
	baseRef := *base
	if baseRef == "" {
		defBranch := e.getenv("DEFAULT_BRANCH")
		if defBranch == "" {
			defBranch = "main"
		}
		baseRef = "origin/" + defBranch
	}

	countOut, err := e.cmdOutput("git", "rev-list", "--count", baseRef+"..")
	if err != nil {
		return fmt.Errorf("counting commits from %s: %w", baseRef, err)
	}
	countStr := strings.TrimSpace(string(countOut))
	count, err := strconv.Atoi(countStr)
	if err != nil {
		return fmt.Errorf("parsing commit count %q: %w", countStr, err)
	}

	outputPath := e.getenv("GITHUB_OUTPUT")
	switch count {
	case 0:
		return appendGitHubOutput(outputPath, e.stdout, "count", "0", "needs_push", "false")
	case 1:
		titleOut, err := e.cmdOutput("git", "log", "-1", "--format=%s")
		if err != nil {
			return fmt.Errorf("reading latest commit subject: %w", err)
		}
		needsPush := true
		if rb := strings.TrimSpace(*remoteBranch); rb != "" {
			remoteTree, remoteTreeErr := e.cmdOutput("git", "rev-parse", "--verify", rb+"^{tree}")
			headTree, headTreeErr := e.cmdOutput("git", "rev-parse", "HEAD^{tree}")
			remoteMsg, remoteMsgErr := e.cmdOutput("git", "log", "-1", "--format=%B", rb)
			headMsg, headMsgErr := e.cmdOutput("git", "log", "-1", "--format=%B", "HEAD")
			if remoteTreeErr == nil && headTreeErr == nil && remoteMsgErr == nil && headMsgErr == nil {
				sameTree := strings.TrimSpace(string(remoteTree)) == strings.TrimSpace(string(headTree))
				sameDraft := hasDraftUntilTrailer(string(remoteMsg)) == hasDraftUntilTrailer(string(headMsg))
				if sameTree && sameDraft {
					needsPush = false
				}
			}
		}
		return appendGitHubOutput(
			outputPath,
			e.stdout,
			"count", "1",
			"title", strings.TrimSpace(string(titleOut)),
			"needs_push", strconv.FormatBool(needsPush),
		)
	default:
		if err := appendGitHubOutput(outputPath, e.stdout, "count", countStr, "needs_push", "false"); err != nil {
			return err
		}
		return fmt.Errorf("unexpected commit count: %d", count)
	}
}

func runUpdatePackage(args []string) error {
	return updatePackageStep(args, defaultUpdatePREnv())
}

func resolvePackagesConfigPath(e updatePREnv) (string, error) {
	if e.packagesConfigPath != "" {
		return e.packagesConfigPath, nil
	}
	if _, err := os.Stat(filepath.Join("pkgs", "list.json")); err == nil {
		return filepath.Join("pkgs", "list.json"), nil
	}
	root, err := gitRepoRoot()
	if err != nil {
		return "", fmt.Errorf("resolving pkgs/list.json: %w", err)
	}
	return filepath.Join(root, "pkgs", "list.json"), nil
}

func updatePackageStep(args []string, e updatePREnv) error {
	fs := flag.NewFlagSet("update-package", flag.ContinueOnError)
	pkgFlag := fs.String("package", "", "Package name (defaults to PACKAGE)")
	bodyFileFlag := fs.String("body-file", "", "Path to write generated PR body (defaults to PR_BODY_FILE)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	pkgName := *pkgFlag
	if pkgName == "" {
		pkgName = e.getenv("PACKAGE")
	}
	if pkgName == "" {
		return fmt.Errorf("--package or PACKAGE is required")
	}
	bodyFile := *bodyFileFlag
	if bodyFile == "" {
		bodyFile = e.getenv("PR_BODY_FILE")
	}

	msgFile, err := os.CreateTemp("", "update-commit-msg-*")
	if err != nil {
		return err
	}
	msgPath := msgFile.Name()
	_ = msgFile.Close()
	defer os.Remove(msgPath)

	if pkgName == "antigravity-cli" || pkgName == "antigravity-hub" {
		oldVerOut, err := e.cmdOutput("nix", "eval", "--raw", "--impure", fmt.Sprintf(".#%s.version", pkgName))
		if err != nil {
			return fmt.Errorf("evaluating old version for %s: %w", pkgName, err)
		}
		oldVer := strings.TrimSpace(string(oldVerOut))

		if err := e.runCmd("nix", "run", "--impure", fmt.Sprintf(".#%s.passthru.updateScript", pkgName)); err != nil {
			return err
		}

		newVerOut, err := e.cmdOutput("nix", "eval", "--raw", "--impure", fmt.Sprintf(".#%s.version", pkgName))
		if err != nil {
			return fmt.Errorf("evaluating new version for %s: %w", pkgName, err)
		}
		newVer := strings.TrimSpace(string(newVerOut))

		if oldVer != newVer {
			msg := fmt.Sprintf("%s: %s -> %s\n", pkgName, oldVer, newVer)
			if clOut, clErr := e.cmdOutput("nix", "eval", "--raw", "--impure", fmt.Sprintf(".#%s.meta.changelog", pkgName)); clErr == nil {
				if changelog := strings.TrimSpace(string(clOut)); changelog != "" {
					msg += fmt.Sprintf("\nChangelog: %s\n", changelog)
				}
			}
			if err := os.WriteFile(msgPath, []byte(msg), 0o644); err != nil {
				return err
			}
		}
	} else {
		if err := e.runCmd("nix-update", "--flake", pkgName, "--use-update-script", "--write-commit-message", msgPath); err != nil {
			return err
		}
	}

	statusOut, err := e.cmdOutput("git", "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("checking git status: %w", err)
	}
	if strings.TrimSpace(string(statusOut)) == "" {
		return nil
	}

	cfgPath, err := resolvePackagesConfigPath(e)
	if err != nil {
		return err
	}
	pf, err := loadPackagesConfig(cfgPath)
	if err != nil {
		return fmt.Errorf("loading %s: %w", cfgPath, err)
	}
	pkgCfg, ok := pf.Packages[pkgName]
	if !ok {
		return fmt.Errorf("package %q not found in %s", pkgName, cfgPath)
	}
	nowFn := e.now
	if nowFn == nil {
		nowFn = time.Now
	}
	decision, err := evaluatePackageReleaseAge(pkgName, pkgCfg, nowFn(), e)
	if err != nil {
		return fmt.Errorf("evaluating minimum release age for %s: %w", pkgName, err)
	}

	if bodyFile != "" {
		if err := os.WriteFile(bodyFile, []byte(formatUpdatePRBody(pkgName, decision)), 0o644); err != nil {
			return fmt.Errorf("writing PR body file %s: %w", bodyFile, err)
		}
	}
	if err := appendGitHubOutput(e.getenv("GITHUB_OUTPUT"), e.stdout, "draft", strconv.FormatBool(decision.Wait)); err != nil {
		return err
	}

	if err := e.runCmd("git", "add", "."); err != nil {
		return err
	}

	msgBytes, err := os.ReadFile(msgPath)
	commitMsg := strings.TrimSpace(string(msgBytes))
	if err != nil || commitMsg == "" {
		commitMsg = fmt.Sprintf("%s: update", pkgName)
	}
	if decision.Wait {
		commitMsg += fmt.Sprintf("\n\n%s%s", draftUntilTrailerPrefix, decision.ReadyAt.UTC().Format(time.RFC3339))
	}
	commitMsg += "\n"
	if err := os.WriteFile(msgPath, []byte(commitMsg), 0o644); err != nil {
		return fmt.Errorf("writing commit message: %w", err)
	}
	return e.runCmd("git", "commit", "--file", msgPath)
}

func runUpdateContainerBaseStep(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("update-container-base does not accept arguments")
	}
	return updateContainerBaseStep(defaultUpdatePREnv())
}

func updateContainerBaseStep(e updatePREnv) error {
	if err := e.runCmd("nix", "run", ".#container-layered.passthru.updateScript"); err != nil {
		return err
	}
	statusOut, err := e.cmdOutput("git", "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("checking git status: %w", err)
	}
	if strings.TrimSpace(string(statusOut)) == "" {
		return nil
	}
	if err := e.runCmd("git", "add", "containers/base-image.json"); err != nil {
		return err
	}
	return e.runCmd("git", "commit", "-m", "Update container base image digest")
}

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/kachick/dotfiles/pkgs/by-name/gi/git-x/internal/gitcmd"
)

const (
	menuActionPRCheckout       = "Check out PR worktree (git x wt pr)"
	menuActionPRBrowse         = "Open PR in browser (gh pr view --web)"
	menuActionPRCheckoutManual = "Check out PR by number/URL (git x wt pr)"

	// TTY `gh pr list` emits 4 header lines before the first PR row.
	// Keeping --header-lines fixed at 4 lets fzf start immediately while gh runs,
	// and keeps short empty/error notices in the non-selectable header area.
	menuPRHeaderLines  = 4
	menuPRLoadingGhost = "Loading pull requests..."
)

type menuPRRepoInfo struct {
	origin   string
	upstream string
}

func detectMenuPRRepos(r *gitcmd.Runner) menuPRRepoInfo {
	var info menuPRRepoInfo
	if rawURL, err := r.Output("remote", "get-url", "origin"); err == nil {
		if repo, ok := parseGitHubRepoURL(rawURL); ok {
			info.origin = repo
		}
	}
	if rawURL, err := r.Output("remote", "get-url", "upstream"); err == nil {
		if repo, ok := parseGitHubRepoURL(rawURL); ok && repo != info.origin {
			info.upstream = repo
		}
	}
	return info
}

func runGHPRListContext(ctx context.Context, workDir, repo string) ([]byte, error) {
	// Keep `gh pr list` TTY output instead of `--json --template` so draft and state colors stay intact.
	args := []string{"pr", "list", "--state", "open"}
	if repo != "" {
		args = append(args, "--repo", repo)
	}
	cmd := exec.CommandContext(ctx, "gh", args...)
	// Bound pipe wait on cancel so grandchild helpers (e.g. wrappers or credential helpers) cannot stall view switching.
	cmd.WaitDelay = 100 * time.Millisecond
	if workDir != "" {
		cmd.Dir = workDir
		cmd.Env = append(gitcmd.IsolatedEnv(os.Environ()), "GH_FORCE_TTY=100%")
	} else {
		cmd.Env = append(os.Environ(), "GH_FORCE_TTY=100%")
	}
	var out bytes.Buffer
	var errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(errBuf.String())
		if detail != "" {
			return nil, fmt.Errorf("gh pr list: %s (%w)", detail, err)
		}
		return nil, fmt.Errorf("gh pr list: %w", err)
	}
	if len(bytes.TrimSpace(out.Bytes())) == 0 {
		if detail := strings.TrimSpace(errBuf.String()); detail != "" {
			return []byte("\n" + detail + "\n"), nil
		}
	}
	return out.Bytes(), nil
}

func renderPRPreview(workDir, repo, rawPR string, stdout, stderr io.Writer) error {
	prNum := strings.TrimPrefix(strings.TrimSpace(rawPR), "#")
	if prNum == "" || strings.HasPrefix(prNum, "-") {
		return nil
	}
	args := []string{"pr", "view", prNum}
	if repo != "" {
		args = append(args, "--repo", repo)
	}
	cols := strings.TrimSpace(os.Getenv("FZF_PREVIEW_COLUMNS"))
	if cols == "" {
		cols = "100%"
	}
	cmd := exec.Command("gh", args...)
	if workDir != "" {
		cmd.Dir = workDir
		cmd.Env = append(gitcmd.IsolatedEnv(os.Environ()), "GH_FORCE_TTY="+cols)
	} else {
		cmd.Env = append(os.Environ(), "GH_FORCE_TTY="+cols)
	}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

func openGHPRInBrowser(workDir, repo, rawPR string, stderr io.Writer) error {
	prNum := strings.TrimPrefix(strings.TrimSpace(rawPR), "#")
	if prNum == "" {
		return nil
	}
	args := []string{"pr", "view", prNum, "--web"}
	if repo != "" {
		args = append(args, "--repo", repo)
	}
	cmd := exec.Command("gh", args...)
	if workDir != "" {
		cmd.Dir = workDir
		cmd.Env = gitcmd.IsolatedEnv(os.Environ())
	}
	cmd.Stdout = stderr
	cmd.Stderr = stderr
	return cmd.Run()
}

func formatMenuPRLoadError(targetRepo string, err error) string {
	title := "Failed to load pull requests"
	if targetRepo != "" {
		title = fmt.Sprintf("Failed to load pull requests (%s)", targetRepo)
	}
	detail := "unknown error"
	if err != nil {
		if collapsed := strings.Join(strings.Fields(err.Error()), " "); collapsed != "" {
			detail = collapsed
		}
	}
	// Keep error text within menuPRHeaderLines (4 lines) so no error line enters the selectable list.
	return fmt.Sprintf(
		"\n\x1b[1;31m%s\x1b[0m\n%s\n\x1b[2mSwitch views (^W/^B/^L/^T/^R), press ^X for manual checkout, or Esc to close.\x1b[0m\n",
		title,
		detail,
	)
}

func menuPRBorderLabel(targetRepo string, canToggleRepo, useUpstream bool) string {
	if targetRepo != "" && canToggleRepo {
		if useUpstream {
			return fmt.Sprintf("🔀 Pull Requests — upstream (%s) (Ctrl-G)", targetRepo)
		}
		return fmt.Sprintf("🔀 Pull Requests — origin (%s) (Ctrl-G)", targetRepo)
	}
	if targetRepo != "" {
		return fmt.Sprintf("🔀 Pull Requests (%s) (Ctrl-G)", targetRepo)
	}
	return "🔀 Pull Requests (Ctrl-G)"
}

func menuPRLoadingBorderLabel(targetRepo string, canToggleRepo, useUpstream bool) string {
	if targetRepo != "" && canToggleRepo {
		if useUpstream {
			return fmt.Sprintf("⏳ Loading PRs — upstream (%s) (Ctrl-G)", targetRepo)
		}
		return fmt.Sprintf("⏳ Loading PRs — origin (%s) (Ctrl-G)", targetRepo)
	}
	if targetRepo != "" {
		return fmt.Sprintf("⏳ Loading PRs (%s) (Ctrl-G)", targetRepo)
	}
	return "⏳ Loading PRs (Ctrl-G)"
}

func fzfActionWithArg(action, arg string) string {
	// Avoid (...) because border labels contain parentheses such as (Ctrl-G), which breaks fzf bind parsing.
	for _, pair := range [][2]string{{"[", "]"}, {"{", "}"}, {"<", ">"}, {"~", "~"}} {
		if !strings.Contains(arg, pair[0]) && !strings.Contains(arg, pair[1]) {
			return action + pair[0] + arg + pair[1]
		}
	}
	sanitized := strings.NewReplacer("[", "(", "]", ")").Replace(arg)
	return action + "[" + sanitized + "]"
}

func menuPRFzfArgs(selfExe, workDir, targetRepo string, canToggleRepo, useUpstream bool, query string) []string {
	previewCmd := fmt.Sprintf(
		"%s menu _preview-pr %s %s {1}",
		shellQuote(selfExe),
		shellQuote(workDir),
		shellQuote(targetRepo),
	)
	header := "ENTER: checkout worktree | ^O: browser | ^X: actions | ^/: preview\n" + menuNavHeader
	expect := menuSwitchKeys + ",ctrl-x"
	if canToggleRepo {
		header = "ENTER: checkout worktree | ^O: browser | Alt-R: switch repo | ^X: actions\n" + menuNavHeader
		expect += ",alt-r"
	}

	browseBind := "ctrl-o:execute-silent(gh pr view {1} --web)"
	if targetRepo != "" {
		browseBind = fmt.Sprintf("ctrl-o:execute-silent(gh pr view {1} --repo %s --web)", shellQuote(targetRepo))
	}

	loadingLabel := menuPRLoadingBorderLabel(targetRepo, canToggleRepo, useUpstream)
	normalLabel := menuPRBorderLabel(targetRepo, canToggleRepo, useUpstream)
	loadBind := fmt.Sprintf("load:%s+change-ghost()", fzfActionWithArg("change-border-label", normalLabel))

	args := menuCommonFzfStyleArgs(loadingLabel, header, expect, query)
	args = append(args,
		"--ansi",
		"--nth=2..",
		"--accept-nth=1",
		"--ghost="+menuPRLoadingGhost,
		fmt.Sprintf("--header-lines=%d", menuPRHeaderLines),
		"--preview="+previewCmd,
		"--preview-window=down",
		"--preview-border=line",
		"--bind="+browseBind,
		"--bind="+loadBind,
	)
	return args
}

func runMenuPRPipeline(
	ctx context.Context,
	fzfCmd *exec.Cmd,
	targetRepo string,
	listFn func(context.Context) ([]byte, error),
) (selectChoice, error) {
	prCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Use os.Pipe so fzfCmd.Stdin receives an *os.File and Wait returns right away on early exit
	// instead of waiting for Go's internal stdin copy goroutine while gh is still running.
	r, w, err := os.Pipe()
	if err != nil {
		return selectChoice{}, fmt.Errorf("failed to create PR list pipe: %w", err)
	}
	fzfCmd.Stdin = r

	var out bytes.Buffer
	fzfCmd.Stdout = &out

	if err := fzfCmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return selectChoice{}, fmt.Errorf("failed to start fzf: %w", err)
	}
	_ = r.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer w.Close()

		rawList, listErr := listFn(prCtx)
		if prCtx.Err() != nil {
			return
		}
		if listErr != nil {
			_, _ = io.WriteString(w, formatMenuPRLoadError(targetRepo, listErr))
			return
		}
		_, _ = w.Write(rawList)
	}()

	fzfErr := fzfCmd.Wait()
	cancel()
	<-done

	return parseFzfCommandResult(fzfErr, out.String())
}

func selectMenuPRStreaming(
	workDir, targetRepo string,
	fzfArgs []string,
	listFn func(context.Context, string, string) ([]byte, error),
	stderr io.Writer,
) (selectChoice, error) {
	fzfCmd := exec.Command("fzf", fzfArgs...)
	fzfCmd.Stderr = stderr
	return runMenuPRPipeline(context.Background(), fzfCmd, targetRepo, func(ctx context.Context) ([]byte, error) {
		return listFn(ctx, workDir, targetRepo)
	})
}

func handleMenuPRsStep(
	selfExe, query, workDir string,
	hasRepo bool,
	ctx gitcmd.RepoContext,
	useUpstream bool,
	ui menuInteractiveUI,
	stdout, stderr io.Writer,
) (menuStepResult, error) {
	if !hasRepo {
		fmt.Fprintln(stderr, "Not inside a git repository; switching to repositories view.")
		return menuStepResult{nextMode: menuModeRepos}, nil
	}

	r := gitcmd.NewIsolated(ctx.ContainerDir, stderr, stderr)
	repos := detectMenuPRRepos(r)
	canToggleRepo := repos.upstream != ""
	if !canToggleRepo {
		useUpstream = false
	}

	targetRepo := repos.origin
	if useUpstream {
		targetRepo = repos.upstream
	}

	fzfArgs := menuPRFzfArgs(selfExe, workDir, targetRepo, canToggleRepo, useUpstream, query)
	choice, err := ui.selectPRItem(workDir, targetRepo, fzfArgs, stderr)
	if err != nil {
		if errors.Is(err, gitcmd.ErrSelectionCanceled) {
			return menuStepResult{done: true}, nil
		}
		return menuStepResult{done: true}, err
	}

	if nextMode, ok := modeFromSwitchKey(choice.Key); ok {
		return menuStepResult{nextMode: nextMode}, nil
	}

	if choice.Key == "alt-r" && canToggleRepo {
		return menuStepResult{nextMode: menuModePRs, togglePRRepo: true}, nil
	}

	prNum := strings.TrimPrefix(strings.TrimSpace(choice.Path), "#")
	switch choice.Key {
	case "":
		if prNum == "" {
			return menuStepResult{done: true}, nil
		}
		return menuStepResult{done: true}, ui.runWTPRInRepo(prNum, targetRepo, workDir, stdout, stderr)
	case "ctrl-x":
		var options []string
		header := "Pull request actions"
		if prNum != "" {
			header = fmt.Sprintf("Action for PR #%s", prNum)
			options = append(options, menuActionPRCheckout, menuActionPRBrowse)
		}
		options = append(options, menuActionPRCheckoutManual, menuActionRefresh, menuActionDeleteMerged, menuActionDeleteMergedWithPR)

		picked, err := ui.chooseAction(header, options, stderr)
		if err != nil {
			if errors.Is(err, gitcmd.ErrSelectionCanceled) {
				return menuStepResult{done: true}, nil
			}
			return menuStepResult{done: true}, err
		}
		if handled, err := runGlobalRepoMaintenanceAction(picked, workDir, ui, stderr); handled {
			return menuStepResult{done: true}, err
		}
		switch picked {
		case menuActionPRCheckout:
			return menuStepResult{done: true}, ui.runWTPRInRepo(prNum, targetRepo, workDir, stdout, stderr)
		case menuActionPRBrowse:
			return menuStepResult{done: true}, ui.browsePR(workDir, targetRepo, prNum, stderr)
		case menuActionPRCheckoutManual:
			spec, err := ui.inputText("PR number, OWNER/REPO#number, URL, or branch: ", "123 or URL", stderr)
			if err != nil {
				if errors.Is(err, gitcmd.ErrSelectionCanceled) {
					return menuStepResult{done: true}, nil
				}
				return menuStepResult{done: true}, err
			}
			return menuStepResult{done: true}, ui.runWTPRInRepo(spec, targetRepo, workDir, stdout, stderr)
		default:
			return menuStepResult{done: true}, fmt.Errorf("unexpected action selection: %q", picked)
		}
	default:
		return menuStepResult{done: true}, fmt.Errorf("unexpected fzf key: %q", choice.Key)
	}
}

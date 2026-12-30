package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kachick/dotfiles/pkgs/by-name/gi/git-x/internal/gitcmd"
)

const (
	defaultReposTimeout    = 60 * time.Second
	maxCapturedOutputBytes = 1 << 20 // 1 MiB per stream per repository
)

type reposConfig struct {
	Repos []string `json:"repos"`
}

type reposSubcommand struct {
	name        string
	description string
	newFlags    func(stderr io.Writer) *flag.FlagSet
	run         func(args []string, stdout, stderr io.Writer) error
}

func allReposSubcommands() []reposSubcommand {
	return []reposSubcommand{
		{
			name:        "status",
			description: "Show status across repositories in parallel",
			newFlags: func(stderr io.Writer) *flag.FlagSet {
				fs, _ := newReposStatusFlagSet(stderr)
				return fs
			},
			run: runReposStatus,
		},
		{
			name:        "exec",
			description: "Run a command across repositories in parallel",
			newFlags: func(stderr io.Writer) *flag.FlagSet {
				fs, _ := newReposExecFlagSet(stderr)
				return fs
			},
			run: runReposExec,
		},
	}
}

func reposCommandSpecs() []cliCommandSpec {
	var specs []cliCommandSpec
	for _, sub := range allReposSubcommands() {
		var flags []cliFlagSpec
		if sub.newFlags != nil {
			flags = extractFlagsFromFlagSet(sub.newFlags(io.Discard), nil)
		}
		specs = append(specs, cliCommandSpec{
			name:        sub.name,
			description: sub.description,
			flags:       flags,
		})
	}
	return specs
}

func printReposUsage(w io.Writer) {
	fmt.Fprintf(w, "Usage: git x repos <subcommand> [options]\n\n")
	fmt.Fprintf(w, "Inspect and run commands across clean-bare repositories in parallel.\n\n")
	fmt.Fprintf(w, "Subcommands:\n")
	for _, sub := range allReposSubcommands() {
		fmt.Fprintf(w, "  %-12s%s\n", sub.name, sub.description)
	}
}

func runRepos(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printReposUsage(stderr)
		return flag.ErrHelp
	}

	subcmd := args[0]
	rest := args[1:]

	switch subcmd {
	case "-h", "--help":
		printReposUsage(stderr)
		return flag.ErrHelp
	case "help":
		printReposUsage(stdout)
		return nil
	}

	for _, sub := range allReposSubcommands() {
		if sub.name == subcmd {
			return sub.run(rest, stdout, stderr)
		}
	}

	printReposUsage(stderr)
	return fmt.Errorf("unknown repos subcommand: %s", subcmd)
}

func defaultReposJobs() int {
	return min(max(runtime.GOMAXPROCS(0), 1), 4)
}

type commonReposOptions struct {
	configPath string
	match      string
	jobs       int
	timeout    time.Duration
	jsonOut    bool
}

func registerCommonReposFlags(fs *flag.FlagSet, opts *commonReposOptions) {
	fs.StringVar(&opts.configPath, "config", "", "path to optional JSON file listing target repositories")
	fs.StringVar(&opts.match, "match", "", "filter repositories containing this substring")
	fs.IntVar(&opts.jobs, "jobs", defaultReposJobs(), "maximum number of repositories to process in parallel")
	fs.DurationVar(&opts.timeout, "timeout", defaultReposTimeout, "per-repository command timeout")
	fs.BoolVar(&opts.jsonOut, "json", false, "output results as JSON")
}

func validateCommonReposOptions(opts commonReposOptions) error {
	if opts.jobs < 1 {
		return fmt.Errorf("invalid --jobs %d: must be >= 1", opts.jobs)
	}
	if opts.timeout <= 0 {
		return fmt.Errorf("invalid --timeout %s: must be > 0", opts.timeout)
	}
	return nil
}

type reposStatusOptions struct {
	commonReposOptions
	dirtyOnly bool
}

func newReposStatusFlagSet(stderr io.Writer) (*flag.FlagSet, *reposStatusOptions) {
	opts := &reposStatusOptions{}
	fs := flag.NewFlagSet("git-x repos status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	registerCommonReposFlags(fs, &opts.commonReposOptions)
	fs.BoolVar(&opts.dirtyOnly, "dirty", false, "show only dirty or errored repositories")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: git x repos status [options]\n\n")
		fmt.Fprintf(stderr, "Check status of repositories in parallel using each default branch worktree.\n\n")
		fs.PrintDefaults()
	}
	return fs, opts
}

type reposExecOptions struct {
	commonReposOptions
	failFast bool
}

func newReposExecFlagSet(stderr io.Writer) (*flag.FlagSet, *reposExecOptions) {
	opts := &reposExecOptions{}
	fs := flag.NewFlagSet("git-x repos exec", flag.ContinueOnError)
	fs.SetOutput(stderr)
	registerCommonReposFlags(fs, &opts.commonReposOptions)
	fs.BoolVar(&opts.failFast, "fail-fast", false, "stop starting remaining commands after the first failure")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: git x repos exec [options] -- <command> [args...]\n\n")
		fmt.Fprintf(stderr, "Run a command directly (without a shell) in each repository's default branch worktree.\n\n")
		fs.PrintDefaults()
	}
	return fs, opts
}

type discoveredRepo struct {
	name string
	dir  string
}

func loadReposConfig(path string) (reposConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return reposConfig{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg reposConfig
	if err := json.Unmarshal(data, &cfg, json.RejectUnknownMembers(true)); err != nil {
		return reposConfig{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg, nil
}

func resolveConfigRepoPath(entry string, roots []string) (string, error) {
	if entry == "" || strings.ContainsRune(entry, '\x00') {
		return "", fmt.Errorf("invalid repository entry %q", entry)
	}
	cleanEntry := filepath.Clean(entry)
	if filepath.IsAbs(cleanEntry) {
		if !isDir(cleanEntry) {
			return "", fmt.Errorf("configured repository directory not found: %s", cleanEntry)
		}
		return cleanEntry, nil
	}
	if cleanEntry == "." || cleanEntry == ".." || strings.HasPrefix(cleanEntry, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("repository entry %q escapes root directory", entry)
	}
	for _, root := range roots {
		cleanRoot := filepath.Clean(root)
		candidate := filepath.Join(cleanRoot, cleanEntry)
		if !isSameOrInside(cleanRoot, candidate) {
			return "", fmt.Errorf("repository entry %q escapes root directory %s", entry, cleanRoot)
		}
		if isDir(candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("configured repository not found under repo roots: %s", entry)
}

func sortRootsLongestFirst(roots []string) []string {
	sorted := slices.Clone(roots)
	slices.SortFunc(sorted, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return sorted
}

func discoverTargetRepos(opts commonReposOptions) ([]discoveredRepo, error) {
	roots, err := resolveRepoRoots()
	if err != nil {
		return nil, err
	}
	sortedRoots := sortRootsLongestFirst(roots)

	var repoDirs []string
	if opts.configPath != "" {
		cfg, err := loadReposConfig(opts.configPath)
		if err != nil {
			return nil, err
		}
		repoDirs = make([]string, 0, len(cfg.Repos))
		for _, entry := range cfg.Repos {
			resolved, err := resolveConfigRepoPath(entry, roots)
			if err != nil {
				return nil, err
			}
			repoDirs = append(repoDirs, resolved)
		}
		slices.Sort(repoDirs)
		repoDirs = slices.Compact(repoDirs)
	} else {
		repoDirs, err = listReposInRoots(roots)
		if err != nil {
			return nil, err
		}
	}

	targets := make([]discoveredRepo, 0, len(repoDirs))
	for _, dir := range repoDirs {
		name := relativeToRoots(dir, sortedRoots)
		if opts.match != "" && !strings.Contains(name, opts.match) {
			continue
		}
		targets = append(targets, discoveredRepo{
			name: name,
			dir:  dir,
		})
	}
	return targets, nil
}

type targetWorktree struct {
	path   string
	branch string
	bare   bool
}

func resolveTargetWorktree(repoDir string) (targetWorktree, error) {
	// Probe repoDir in isolation so caller GIT_DIR/GIT_WORK_TREE never redirects discovery.
	r := gitcmd.NewIsolated(repoDir, io.Discard, io.Discard)
	commonDir, err := r.Output("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return targetWorktree{}, errors.New("not inside a git repository")
	}
	commonDir = filepath.Clean(commonDir)

	commonRunner := gitcmd.NewIsolated(commonDir, io.Discard, io.Discard)
	isBareStr, err := commonRunner.Output("rev-parse", "--is-bare-repository")
	if err != nil {
		return targetWorktree{}, err
	}
	isBare := isBareStr == "true"

	wts, err := gitcmd.ListWorktrees(commonRunner)
	if err != nil {
		return targetWorktree{}, err
	}
	if len(wts) == 0 {
		if isBare {
			return targetWorktree{bare: true}, nil
		}
		return targetWorktree{}, errors.New("no active worktree found")
	}

	defaultBranch, err := gitcmd.DetectDefaultBranch(commonRunner, commonDir, isBare)
	if err == nil && defaultBranch != "" {
		for _, wt := range wts {
			if wt.Branch == defaultBranch {
				return targetWorktree{
					path:   wt.Path,
					branch: wt.Branch,
				}, nil
			}
		}
	}

	slices.SortFunc(wts, func(a, b gitcmd.Worktree) int {
		return strings.Compare(a.Path, b.Path)
	})
	return targetWorktree{
		path:   wts[0].Path,
		branch: wts[0].Branch,
	}, nil
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	remaining := l.limit - l.buf.Len()
	if remaining <= 0 {
		l.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = l.buf.Write(p[:remaining])
		l.truncated = true
		return len(p), nil
	}
	return l.buf.Write(p)
}

func (l *limitedBuffer) String() string {
	return l.buf.String()
}

type repoStatusResult struct {
	Repo      string `json:"repo"`
	Worktree  string `json:"worktree,omitzero"`
	Branch    string `json:"branch,omitzero"`
	State     string `json:"state"`
	Changed   int    `json:"changed,omitzero"`
	Untracked int    `json:"untracked,omitzero"`
	Ahead     int    `json:"ahead,omitzero"`
	Behind    int    `json:"behind,omitzero"`
	Error     string `json:"error,omitzero"`
}

func parsePorcelainV2Status(raw []byte) (branch string, changed, untracked, ahead, behind int, err error) {
	tokens := bytes.Split(raw, []byte{0})
	for i := 0; i < len(tokens); i++ {
		tok := string(tokens[i])
		if tok == "" {
			continue
		}
		switch {
		case strings.HasPrefix(tok, "# branch.head "):
			branch = strings.TrimPrefix(tok, "# branch.head ")
		case strings.HasPrefix(tok, "# branch.ab "):
			ab := strings.TrimPrefix(tok, "# branch.ab ")
			fields := strings.Fields(ab)
			if len(fields) == 2 {
				if a, ok := strings.CutPrefix(fields[0], "+"); ok {
					ahead, err = strconv.Atoi(a)
					if err != nil {
						return "", 0, 0, 0, 0, fmt.Errorf("parse ahead count %q: %w", fields[0], err)
					}
				}
				if b, ok := strings.CutPrefix(fields[1], "-"); ok {
					behind, err = strconv.Atoi(b)
					if err != nil {
						return "", 0, 0, 0, 0, fmt.Errorf("parse behind count %q: %w", fields[1], err)
					}
				}
			}
		case strings.HasPrefix(tok, "2 "):
			changed++
			// In porcelain v2 with -z, rename/copy records are followed by an extra NUL-terminated origPath token.
			i++
		case strings.HasPrefix(tok, "1 "), strings.HasPrefix(tok, "u "):
			changed++
		case strings.HasPrefix(tok, "? "):
			untracked++
		}
	}
	return branch, changed, untracked, ahead, behind, nil
}

func checkOneRepoStatus(parentCtx context.Context, timeout time.Duration, repo discoveredRepo) repoStatusResult {
	target, err := resolveTargetWorktree(repo.dir)
	if err != nil {
		return repoStatusResult{
			Repo:  repo.name,
			State: "error",
			Error: err.Error(),
		}
	}
	if target.bare {
		return repoStatusResult{
			Repo:  repo.name,
			State: "bare",
		}
	}

	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "status", "--porcelain=v2", "--branch", "-z")
	cmd.Dir = target.path
	cmd.Env = append(gitcmd.IsolatedEnv(os.Environ()), "GIT_OPTIONAL_LOCKS=0")

	stdout := &limitedBuffer{limit: maxCapturedOutputBytes}
	stderr := &limitedBuffer{limit: maxCapturedOutputBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			msg = fmt.Sprintf("timed out after %s", timeout)
		} else if msg == "" {
			msg = err.Error()
		}
		return repoStatusResult{
			Repo:     repo.name,
			Worktree: target.path,
			Branch:   target.branch,
			State:    "error",
			Error:    msg,
		}
	}
	if stdout.truncated {
		return repoStatusResult{
			Repo:     repo.name,
			Worktree: target.path,
			Branch:   target.branch,
			State:    "error",
			Error:    "git status output exceeded 1 MiB limit",
		}
	}

	branch, changed, untracked, ahead, behind, err := parsePorcelainV2Status(stdout.buf.Bytes())
	if err != nil {
		return repoStatusResult{
			Repo:     repo.name,
			Worktree: target.path,
			Branch:   target.branch,
			State:    "error",
			Error:    err.Error(),
		}
	}
	if branch == "" {
		branch = target.branch
	}

	state := "clean"
	if changed > 0 || untracked > 0 {
		state = "dirty"
	}
	return repoStatusResult{
		Repo:      repo.name,
		Worktree:  target.path,
		Branch:    branch,
		State:     state,
		Changed:   changed,
		Untracked: untracked,
		Ahead:     ahead,
		Behind:    behind,
	}
}

func runParallelRepos[T any](ctx context.Context, repos []discoveredRepo, jobs int, fn func(context.Context, discoveredRepo) T) []T {
	results := make([]T, len(repos))
	if len(repos) == 0 {
		return results
	}

	workerCount := min(jobs, len(repos))
	idxCh := make(chan int, len(repos))
	for i := range repos {
		idxCh <- i
	}
	close(idxCh)

	var wg sync.WaitGroup
	for range workerCount {
		wg.Go(func() {
			for i := range idxCh {
				results[i] = fn(ctx, repos[i])
			}
		})
	}
	wg.Wait()
	return results
}

func runReposStatus(args []string, stdout, stderr io.Writer) error {
	fs, opts := newReposStatusFlagSet(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if len(fs.Args()) != 0 {
		fs.Usage()
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if err := validateCommonReposOptions(opts.commonReposOptions); err != nil {
		return err
	}

	repos, err := discoverTargetRepos(opts.commonReposOptions)
	if err != nil {
		return err
	}

	results := runParallelRepos(context.Background(), repos, opts.jobs, func(ctx context.Context, repo discoveredRepo) repoStatusResult {
		return checkOneRepoStatus(ctx, opts.timeout, repo)
	})

	filtered := make([]repoStatusResult, 0, len(results))
	errorCount := 0
	for _, res := range results {
		if res.State == "error" {
			errorCount++
		}
		if opts.dirtyOnly && res.State != "dirty" && res.State != "error" {
			continue
		}
		filtered = append(filtered, res)
	}

	if opts.jsonOut {
		data, err := json.Marshal(filtered)
		if err != nil {
			return fmt.Errorf("marshal status JSON: %w", err)
		}
		if _, err := fmt.Fprintf(stdout, "%s\n", data); err != nil {
			return err
		}
	} else {
		for _, res := range filtered {
			if _, err := fmt.Fprintln(stdout, formatRepoStatusLine(res)); err != nil {
				return err
			}
		}
	}

	if errorCount > 0 {
		return fmt.Errorf("%d repository status check(s) failed", errorCount)
	}
	return nil
}

func formatRepoStatusLine(res repoStatusResult) string {
	switch res.State {
	case "bare":
		return fmt.Sprintf("%-40s  %-16s  bare", res.Repo, "-")
	case "error":
		return fmt.Sprintf("%-40s  %-16s  error: %s", res.Repo, orDash(res.Branch), res.Error)
	default:
		var details []string
		if res.Changed > 0 {
			details = append(details, fmt.Sprintf("%d changed", res.Changed))
		}
		if res.Untracked > 0 {
			details = append(details, fmt.Sprintf("%d untracked", res.Untracked))
		}
		if res.Ahead > 0 {
			details = append(details, fmt.Sprintf("+%d", res.Ahead))
		}
		if res.Behind > 0 {
			details = append(details, fmt.Sprintf("-%d", res.Behind))
		}
		if len(details) == 0 {
			return fmt.Sprintf("%-40s  %-16s  clean", res.Repo, orDash(res.Branch))
		}
		return fmt.Sprintf("%-40s  %-16s  %s (%s)", res.Repo, orDash(res.Branch), res.State, strings.Join(details, ", "))
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

type repoExecResult struct {
	Repo      string `json:"repo"`
	Worktree  string `json:"worktree,omitzero"`
	Branch    string `json:"branch,omitzero"`
	Skipped   bool   `json:"skipped,omitzero"`
	ExitCode  int    `json:"exitCode"`
	Stdout    string `json:"stdout,omitzero"`
	Stderr    string `json:"stderr,omitzero"`
	Truncated bool   `json:"truncated,omitzero"`
	Error     string `json:"error,omitzero"`
}

func runOneRepoExec(parentCtx context.Context, timeout time.Duration, repo discoveredRepo, argv []string) repoExecResult {
	if err := parentCtx.Err(); err != nil {
		return repoExecResult{
			Repo:     repo.name,
			Skipped:  true,
			ExitCode: -1,
			Error:    err.Error(),
		}
	}

	target, err := resolveTargetWorktree(repo.dir)
	if err != nil {
		return repoExecResult{
			Repo:     repo.name,
			ExitCode: -1,
			Error:    err.Error(),
		}
	}
	if target.bare {
		return repoExecResult{
			Repo:     repo.name,
			Skipped:  true,
			ExitCode: 0,
			Error:    "bare repository has no active worktree",
		}
	}

	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = target.path
	cmd.Env = gitcmd.IsolatedEnv(os.Environ())

	stdout := &limitedBuffer{limit: maxCapturedOutputBytes}
	stderr := &limitedBuffer{limit: maxCapturedOutputBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err = cmd.Run()
	exitCode := 0
	errMsg := ""
	if err != nil {
		exitCode = -1
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			exitCode = exitErr.ExitCode()
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			errMsg = fmt.Sprintf("timed out after %s", timeout)
		} else {
			errMsg = err.Error()
		}
	}

	return repoExecResult{
		Repo:      repo.name,
		Worktree:  target.path,
		Branch:    target.branch,
		ExitCode:  exitCode,
		Stdout:    stdout.String(),
		Stderr:    stderr.String(),
		Truncated: stdout.truncated || stderr.truncated,
		Error:     errMsg,
	}
}

func runReposExec(args []string, stdout, stderr io.Writer) error {
	fs, opts := newReposExecFlagSet(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	argv := fs.Args()
	if len(argv) == 0 {
		fs.Usage()
		return errors.New("missing command to execute after --")
	}
	if err := validateCommonReposOptions(opts.commonReposOptions); err != nil {
		return err
	}

	repos, err := discoverTargetRepos(opts.commonReposOptions)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	results := runParallelRepos(ctx, repos, opts.jobs, func(runCtx context.Context, repo discoveredRepo) repoExecResult {
		res := runOneRepoExec(runCtx, opts.timeout, repo, argv)
		if opts.failFast && !res.Skipped && res.ExitCode != 0 {
			cancel()
		}
		return res
	})

	failedCount := 0
	for _, res := range results {
		if !res.Skipped && res.ExitCode != 0 {
			failedCount++
		}
	}

	if opts.jsonOut {
		data, err := json.Marshal(results)
		if err != nil {
			return fmt.Errorf("marshal exec JSON: %w", err)
		}
		if _, err := fmt.Fprintf(stdout, "%s\n", data); err != nil {
			return err
		}
	} else {
		for _, res := range results {
			header := fmt.Sprintf("==> %s", res.Repo)
			if res.Branch != "" {
				header += fmt.Sprintf(" (%s)", res.Branch)
			}
			if res.Skipped {
				header += fmt.Sprintf(" [skipped: %s]", res.Error)
			} else if res.ExitCode != 0 {
				header += fmt.Sprintf(" [exit %d]", res.ExitCode)
			}
			if _, err := fmt.Fprintln(stdout, header); err != nil {
				return err
			}
			if res.Stdout != "" {
				if _, err := io.WriteString(stdout, res.Stdout); err != nil {
					return err
				}
				if !strings.HasSuffix(res.Stdout, "\n") {
					_, _ = fmt.Fprintln(stdout)
				}
			}
			if res.Stderr != "" {
				if _, err := io.WriteString(stderr, res.Stderr); err != nil {
					return err
				}
				if !strings.HasSuffix(res.Stderr, "\n") {
					_, _ = fmt.Fprintln(stderr)
				}
			}
			if res.Truncated {
				_, _ = fmt.Fprintf(stderr, "warning: output truncated at %d bytes for %s\n", maxCapturedOutputBytes, res.Repo)
			}
		}
	}

	if failedCount > 0 {
		return fmt.Errorf("%d repository command(s) failed", failedCount)
	}
	return nil
}

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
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
	maxReposConfigBytes    = 1 << 20 // 1 MiB config file or stdin limit
)

type reposConfig struct {
	Repos []string `json:"repos"`
}

type reposSubcommand struct {
	name        string
	description string
	newFlags    func(stderr io.Writer) *flag.FlagSet
	subcommands func() []cliCommandSpec
	run         func(args []string, stdin io.Reader, stdout, stderr io.Writer) error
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
			name:        "sync",
			description: "Clone missing repositories and fast-forward default branches in parallel",
			newFlags: func(stderr io.Writer) *flag.FlagSet {
				fs, _ := newReposSyncFlagSet(stderr)
				return fs
			},
			run: runReposSync,
		},
		{
			name:        "wt",
			description: "Create named worktrees across repositories in parallel",
			subcommands: reposWTCommandSpecs,
			run:         runReposWT,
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

func reposWTCommandSpecs() []cliCommandSpec {
	fs, _ := newReposWTAddFlagSet(io.Discard)
	return []cliCommandSpec{
		{
			name:        "add",
			description: "Create a worktree from each repository's remote default branch in parallel",
			flags:       extractFlagsFromFlagSet(fs, nil),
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
		var subSpecs []cliCommandSpec
		if sub.subcommands != nil {
			subSpecs = sub.subcommands()
		}
		specs = append(specs, cliCommandSpec{
			name:        sub.name,
			description: sub.description,
			flags:       flags,
			subcommands: subSpecs,
		})
	}
	return specs
}

func printReposUsage(w io.Writer) {
	fmt.Fprintf(w, "Usage: git x repos <subcommand> [options]\n\n")
	fmt.Fprintf(w, "Inspect, sync, and run commands across clean-bare repositories in parallel.\n\n")
	fmt.Fprintf(w, "Subcommands:\n")
	for _, sub := range allReposSubcommands() {
		fmt.Fprintf(w, "  %-12s%s\n", sub.name, sub.description)
	}
}

func runRepos(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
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
			return sub.run(rest, stdin, stdout, stderr)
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
	fs.StringVar(&opts.configPath, "config", "", "path to optional JSON file listing target repositories (use - for stdin)")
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
	worktree  string
	dirtyOnly bool
}

func newReposStatusFlagSet(stderr io.Writer) (*flag.FlagSet, *reposStatusOptions) {
	opts := &reposStatusOptions{}
	fs := flag.NewFlagSet("git-x repos status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	registerCommonReposFlags(fs, &opts.commonReposOptions)
	fs.StringVar(&opts.worktree, "worktree", "", "target worktree branch or directory name (defaults to default branch)")
	fs.BoolVar(&opts.dirtyOnly, "dirty", false, "show only dirty or errored repositories")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: git x repos status [options]\n\n")
		fmt.Fprintf(stderr, "Check status of repositories in parallel using each default branch or named worktree.\n\n")
		fs.PrintDefaults()
	}
	return fs, opts
}

type reposWTAddOptions struct {
	commonReposOptions
	name     string
	trust    bool
	failFast bool
}

func newReposWTAddFlagSet(stderr io.Writer) (*flag.FlagSet, *reposWTAddOptions) {
	opts := &reposWTAddOptions{}
	fs := flag.NewFlagSet("git-x repos wt add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	registerCommonReposFlags(fs, &opts.commonReposOptions)
	fs.StringVar(&opts.name, "name", "", "worktree and branch name to create (defaults to sandbox-<6-hex>)")
	fs.BoolVar(&opts.trust, "trust", false, "run direnv allow if .envrc exists in created worktrees")
	fs.BoolVar(&opts.failFast, "fail-fast", false, "stop starting remaining worktree creations after the first failure")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: git x repos wt add [options]\n\n")
		fmt.Fprintf(stderr, "Fetch remotes and create a flat worktree from each repository's remote default branch in parallel.\n\n")
		fs.PrintDefaults()
	}
	return fs, opts
}

type reposSyncOptions struct {
	commonReposOptions
	trust    bool
	failFast bool
}

func newReposSyncFlagSet(stderr io.Writer) (*flag.FlagSet, *reposSyncOptions) {
	opts := &reposSyncOptions{}
	fs := flag.NewFlagSet("git-x repos sync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	registerCommonReposFlags(fs, &opts.commonReposOptions)
	fs.BoolVar(&opts.trust, "trust", false, "run direnv allow if .envrc exists when cloning a repository")
	fs.BoolVar(&opts.failFast, "fail-fast", false, "stop starting remaining syncs after the first failure")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: git x repos sync [options]\n\n")
		fmt.Fprintf(stderr, "Clone missing repositories from --config and fast-forward default branches in parallel.\n\n")
		fs.PrintDefaults()
	}
	return fs, opts
}

type reposExecOptions struct {
	commonReposOptions
	worktree  string
	dirtyOnly bool
	failFast  bool
}

func newReposExecFlagSet(stderr io.Writer) (*flag.FlagSet, *reposExecOptions) {
	opts := &reposExecOptions{}
	fs := flag.NewFlagSet("git-x repos exec", flag.ContinueOnError)
	fs.SetOutput(stderr)
	registerCommonReposFlags(fs, &opts.commonReposOptions)
	fs.StringVar(&opts.worktree, "worktree", "", "target worktree branch or directory name (defaults to default branch)")
	fs.BoolVar(&opts.dirtyOnly, "dirty", false, "run only in dirty repositories")
	fs.BoolVar(&opts.failFast, "fail-fast", false, "stop starting remaining commands after the first failure")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: git x repos exec [options] -- <command> [args...]\n\n")
		fmt.Fprintf(stderr, "Run a command directly (without a shell) in each repository's default branch or named worktree.\n\n")
		fs.PrintDefaults()
	}
	return fs, opts
}

type discoveredRepo struct {
	name     string
	dir      string
	cloneURL string
}

func readBoundedConfig(r io.Reader, source string) ([]byte, error) {
	if r == nil {
		return nil, fmt.Errorf("read config %s: nil reader", source)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxReposConfigBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", source, err)
	}
	if len(data) > maxReposConfigBytes {
		return nil, fmt.Errorf("config %s exceeds %d byte limit", source, maxReposConfigBytes)
	}
	return data, nil
}

func loadReposConfig(path string, stdin io.Reader) (reposConfig, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = readBoundedConfig(stdin, "stdin")
	} else {
		f, openErr := os.Open(path)
		if openErr != nil {
			return reposConfig{}, fmt.Errorf("read config %s: %w", path, openErr)
		}
		defer f.Close()
		data, err = readBoundedConfig(f, path)
	}
	if err != nil {
		return reposConfig{}, err
	}
	var cfg reposConfig
	if err := json.Unmarshal(data, &cfg, json.RejectUnknownMembers(true)); err != nil {
		return reposConfig{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg, nil
}

type resolvedConfigEntry struct {
	dir      string
	cloneURL string
}

func resolveConfigRepoEntry(entry string, roots []string, allowMissing bool) (resolvedConfigEntry, error) {
	if entry == "" || strings.ContainsRune(entry, '\x00') {
		return resolvedConfigEntry{}, fmt.Errorf("invalid repository entry %q", entry)
	}
	cleanEntry := filepath.Clean(entry)
	if filepath.IsAbs(cleanEntry) {
		if !isDir(cleanEntry) {
			return resolvedConfigEntry{}, fmt.Errorf("configured repository directory not found: %s", cleanEntry)
		}
		return resolvedConfigEntry{dir: cleanEntry}, nil
	}
	if cleanEntry == "." || cleanEntry == ".." || strings.HasPrefix(cleanEntry, ".."+string(filepath.Separator)) {
		return resolvedConfigEntry{}, fmt.Errorf("repository entry %q escapes root directory", entry)
	}

	// First match relative paths directly under repo roots (e.g. github.com/owner/repo or nested GitLab groups).
	if !strings.Contains(entry, "://") && !strings.Contains(entry, ":") {
		for _, root := range roots {
			cleanRoot := filepath.Clean(root)
			candidate := filepath.Join(cleanRoot, cleanEntry)
			if !isSameOrInside(cleanRoot, candidate) {
				return resolvedConfigEntry{}, fmt.Errorf("repository entry %q escapes root directory %s", entry, cleanRoot)
			}
			if isDir(candidate) {
				return resolvedConfigEntry{dir: candidate}, nil
			}
		}
	}

	// Fall back to repository specs (owner/repo, host/owner/repo, or URLs) so gh output works directly.
	host, owner, repo, cloneURL, specErr := resolveRepoSpec(entry, "")
	if specErr == nil {
		rel := filepath.Join(host, owner, repo)
		for _, root := range roots {
			cleanRoot := filepath.Clean(root)
			candidate := filepath.Join(cleanRoot, rel)
			if !isSameOrInside(cleanRoot, candidate) {
				return resolvedConfigEntry{}, fmt.Errorf("repository entry %q escapes root directory %s", entry, cleanRoot)
			}
			if isDir(candidate) {
				return resolvedConfigEntry{dir: candidate, cloneURL: cloneURL}, nil
			}
		}
		if allowMissing {
			if len(roots) == 0 {
				return resolvedConfigEntry{}, errors.New("no repository root directories resolved")
			}
			cleanRoot := filepath.Clean(roots[0])
			candidate := filepath.Join(cleanRoot, rel)
			if !isSameOrInside(cleanRoot, candidate) {
				return resolvedConfigEntry{}, fmt.Errorf("repository entry %q escapes root directory %s", entry, cleanRoot)
			}
			return resolvedConfigEntry{dir: candidate, cloneURL: cloneURL}, nil
		}
		return resolvedConfigEntry{}, fmt.Errorf("configured repository not found under repo roots: %s", entry)
	}

	if allowMissing {
		return resolvedConfigEntry{}, fmt.Errorf("cannot resolve repository %q: %w", entry, specErr)
	}
	return resolvedConfigEntry{}, fmt.Errorf("configured repository not found under repo roots: %s", entry)
}

func resolveConfigRepoPath(entry string, roots []string) (string, error) {
	resolved, err := resolveConfigRepoEntry(entry, roots, false)
	if err != nil {
		return "", err
	}
	return resolved.dir, nil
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

func discoverTargetRepos(opts commonReposOptions, stdin io.Reader, allowMissing bool) ([]discoveredRepo, error) {
	roots, err := resolveRepoRoots()
	if err != nil {
		return nil, err
	}
	sortedRoots := sortRootsLongestFirst(roots)

	var entries []resolvedConfigEntry
	if opts.configPath != "" {
		cfg, err := loadReposConfig(opts.configPath, stdin)
		if err != nil {
			return nil, err
		}
		entries = make([]resolvedConfigEntry, 0, len(cfg.Repos))
		for _, raw := range cfg.Repos {
			resolved, err := resolveConfigRepoEntry(raw, roots, allowMissing)
			if err != nil {
				return nil, err
			}
			entries = append(entries, resolved)
		}
		slices.SortFunc(entries, func(a, b resolvedConfigEntry) int {
			return strings.Compare(a.dir, b.dir)
		})
		entries = slices.CompactFunc(entries, func(a, b resolvedConfigEntry) bool {
			return a.dir == b.dir
		})
	} else {
		repoDirs, err := listReposInRoots(roots)
		if err != nil {
			return nil, err
		}
		entries = make([]resolvedConfigEntry, 0, len(repoDirs))
		for _, dir := range repoDirs {
			entries = append(entries, resolvedConfigEntry{dir: dir})
		}
	}

	targets := make([]discoveredRepo, 0, len(entries))
	for _, entry := range entries {
		name := relativeToRoots(entry.dir, sortedRoots)
		if opts.match != "" && !strings.Contains(name, opts.match) {
			continue
		}
		targets = append(targets, discoveredRepo{
			name:     name,
			dir:      entry.dir,
			cloneURL: entry.cloneURL,
		})
	}
	return targets, nil
}

type targetWorktree struct {
	commonDir string
	path      string
	branch    string
	bare      bool
}

func resolveTargetWorktree(repoDir, worktreeName string, requireDefault bool) (targetWorktree, error) {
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

	if worktreeName != "" {
		sanitized := strings.ReplaceAll(worktreeName, "/", "-")
		for _, wt := range wts {
			label := wtWorktreeLabel(repoDir, wt.Path)
			if wt.Branch == worktreeName || label == worktreeName || label == sanitized {
				return targetWorktree{
					commonDir: commonDir,
					path:      wt.Path,
					branch:    wt.Branch,
				}, nil
			}
		}
		return targetWorktree{}, fmt.Errorf("worktree %q not found", worktreeName)
	}

	if len(wts) == 0 {
		if isBare {
			return targetWorktree{commonDir: commonDir, bare: true}, nil
		}
		return targetWorktree{}, errors.New("no active worktree found")
	}

	defaultBranch, err := gitcmd.DetectDefaultBranch(commonRunner, commonDir, isBare)
	if err == nil && defaultBranch != "" {
		for _, wt := range wts {
			if wt.Branch == defaultBranch {
				return targetWorktree{
					commonDir: commonDir,
					path:      wt.Path,
					branch:    wt.Branch,
				}, nil
			}
		}
		if requireDefault {
			return targetWorktree{}, fmt.Errorf("default branch %q has no active worktree", defaultBranch)
		}
	} else if requireDefault {
		return targetWorktree{}, errors.New("cannot detect default branch")
	}

	slices.SortFunc(wts, func(a, b gitcmd.Worktree) int {
		return strings.Compare(a.Path, b.Path)
	})
	return targetWorktree{
		commonDir: commonDir,
		path:      wts[0].Path,
		branch:    wts[0].Branch,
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

type worktreeStatus struct {
	branch    string
	changed   int
	untracked int
	ahead     int
	behind    int
}

func inspectWorktreeStatus(ctx context.Context, timeout time.Duration, worktreePath string) (worktreeStatus, error) {
	cmd := exec.CommandContext(ctx, "git", "status", "--porcelain=v2", "--branch", "-z")
	cmd.Dir = worktreePath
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
		return worktreeStatus{}, errors.New(msg)
	}
	if stdout.truncated {
		return worktreeStatus{}, errors.New("git status output exceeded 1 MiB limit")
	}

	branch, changed, untracked, ahead, behind, err := parsePorcelainV2Status(stdout.buf.Bytes())
	if err != nil {
		return worktreeStatus{}, err
	}
	return worktreeStatus{
		branch:    branch,
		changed:   changed,
		untracked: untracked,
		ahead:     ahead,
		behind:    behind,
	}, nil
}

func checkOneRepoStatus(parentCtx context.Context, opts reposStatusOptions, repo discoveredRepo) repoStatusResult {
	target, err := resolveTargetWorktree(repo.dir, opts.worktree, false)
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

	ctx, cancel := context.WithTimeout(parentCtx, opts.timeout)
	defer cancel()

	st, err := inspectWorktreeStatus(ctx, opts.timeout, target.path)
	if err != nil {
		return repoStatusResult{
			Repo:     repo.name,
			Worktree: target.path,
			Branch:   target.branch,
			State:    "error",
			Error:    err.Error(),
		}
	}
	branch := st.branch
	if branch == "" {
		branch = target.branch
	}

	state := "clean"
	if st.changed > 0 || st.untracked > 0 {
		state = "dirty"
	}
	return repoStatusResult{
		Repo:      repo.name,
		Worktree:  target.path,
		Branch:    branch,
		State:     state,
		Changed:   st.changed,
		Untracked: st.untracked,
		Ahead:     st.ahead,
		Behind:    st.behind,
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

func runReposStatus(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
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

	repos, err := discoverTargetRepos(opts.commonReposOptions, stdin, false)
	if err != nil {
		return err
	}

	results := runParallelRepos(context.Background(), repos, opts.jobs, func(ctx context.Context, repo discoveredRepo) repoStatusResult {
		return checkOneRepoStatus(ctx, *opts, repo)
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

func runGitIsolatedContext(ctx context.Context, timeout time.Duration, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = gitcmd.IsolatedEnv(os.Environ())

	stdout := &limitedBuffer{limit: maxCapturedOutputBytes}
	stderr := &limitedBuffer{limit: maxCapturedOutputBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			msg = fmt.Sprintf("timed out after %s", timeout)
		} else if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

type repoSyncResult struct {
	Repo     string `json:"repo"`
	Worktree string `json:"worktree,omitzero"`
	Branch   string `json:"branch,omitzero"`
	Action   string `json:"action"`
	Before   string `json:"before,omitzero"`
	After    string `json:"after,omitzero"`
	Error    string `json:"error,omitzero"`
}

func syncOneRepo(parentCtx context.Context, timeout time.Duration, trust bool, repo discoveredRepo) repoSyncResult {
	if err := parentCtx.Err(); err != nil {
		return repoSyncResult{
			Repo:   repo.name,
			Action: "skipped",
			Error:  err.Error(),
		}
	}

	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	gitDir := filepath.Join(repo.dir, ".git")
	if _, statErr := os.Stat(gitDir); os.IsNotExist(statErr) {
		if repo.cloneURL == "" {
			return repoSyncResult{
				Repo:   repo.name,
				Action: "error",
				Error:  "repository not found locally and has no clone URL",
			}
		}
		if err := os.MkdirAll(repo.dir, 0o755); err != nil {
			return repoSyncResult{
				Repo:   repo.name,
				Action: "error",
				Error:  fmt.Sprintf("create repository directory %s: %v", repo.dir, err),
			}
		}
		if _, err := runGitIsolatedContext(ctx, timeout, "", "clone", "--bare", "--", repo.cloneURL, gitDir); err != nil {
			_ = os.Remove(repo.dir)
			return repoSyncResult{
				Repo:   repo.name,
				Action: "error",
				Error:  err.Error(),
			}
		}

		var initOut bytes.Buffer
		initErr := &limitedBuffer{limit: maxCapturedOutputBytes}
		if err := initCleanBare(repo.dir, trust, &initOut, initErr); err != nil {
			msg := strings.TrimSpace(initErr.String())
			if msg == "" {
				msg = err.Error()
			}
			return repoSyncResult{
				Repo:   repo.name,
				Action: "error",
				Error:  msg,
			}
		}

		wtPath := strings.TrimSpace(initOut.String())
		branch, _ := runGitIsolatedContext(ctx, timeout, wtPath, "symbolic-ref", "--short", "HEAD")
		after, _ := runGitIsolatedContext(ctx, timeout, wtPath, "rev-parse", "HEAD")
		return repoSyncResult{
			Repo:     repo.name,
			Worktree: wtPath,
			Branch:   branch,
			Action:   "cloned",
			After:    after,
		}
	} else if statErr != nil {
		return repoSyncResult{
			Repo:   repo.name,
			Action: "error",
			Error:  statErr.Error(),
		}
	}

	target, err := resolveTargetWorktree(repo.dir, "", true)
	if err != nil {
		return repoSyncResult{
			Repo:   repo.name,
			Action: "error",
			Error:  err.Error(),
		}
	}
	if target.bare {
		return repoSyncResult{
			Repo:   repo.name,
			Action: "error",
			Error:  "bare repository has no active default branch worktree",
		}
	}

	st, err := inspectWorktreeStatus(ctx, timeout, target.path)
	if err != nil {
		return repoSyncResult{
			Repo:     repo.name,
			Worktree: target.path,
			Branch:   target.branch,
			Action:   "error",
			Error:    err.Error(),
		}
	}
	if st.changed > 0 || st.untracked > 0 {
		return repoSyncResult{
			Repo:     repo.name,
			Worktree: target.path,
			Branch:   target.branch,
			Action:   "error",
			Error:    "default branch worktree is dirty",
		}
	}

	before, _ := runGitIsolatedContext(ctx, timeout, target.path, "rev-parse", "HEAD")
	commonRunner := gitcmd.NewIsolated(target.commonDir, io.Discard, io.Discard)
	remote, err := detectUpstreamRemote(commonRunner)
	if err != nil {
		return repoSyncResult{
			Repo:     repo.name,
			Worktree: target.path,
			Branch:   target.branch,
			Action:   "error",
			Before:   before,
			Error:    err.Error(),
		}
	}

	if _, err := runGitIsolatedContext(ctx, timeout, target.commonDir, "remote", "update", remote, "--prune"); err != nil {
		return repoSyncResult{
			Repo:     repo.name,
			Worktree: target.path,
			Branch:   target.branch,
			Action:   "error",
			Before:   before,
			Error:    err.Error(),
		}
	}
	if _, err := runGitIsolatedContext(ctx, timeout, target.path, "pull", "--ff-only", "--prune", "--", remote, target.branch); err != nil {
		return repoSyncResult{
			Repo:     repo.name,
			Worktree: target.path,
			Branch:   target.branch,
			Action:   "error",
			Before:   before,
			Error:    err.Error(),
		}
	}

	after, _ := runGitIsolatedContext(ctx, timeout, target.path, "rev-parse", "HEAD")
	action := "up-to-date"
	if before != after {
		action = "updated"
	}
	return repoSyncResult{
		Repo:     repo.name,
		Worktree: target.path,
		Branch:   target.branch,
		Action:   action,
		Before:   before,
		After:    after,
	}
}

func formatRepoSyncLine(res repoSyncResult) string {
	switch res.Action {
	case "error", "skipped":
		return fmt.Sprintf("%-40s  %-16s  %s: %s", res.Repo, orDash(res.Branch), res.Action, res.Error)
	case "updated":
		return fmt.Sprintf("%-40s  %-16s  updated (%s..%s)", res.Repo, orDash(res.Branch), shortSHA(res.Before), shortSHA(res.After))
	case "cloned":
		if res.After != "" {
			return fmt.Sprintf("%-40s  %-16s  cloned (%s)", res.Repo, orDash(res.Branch), shortSHA(res.After))
		}
		return fmt.Sprintf("%-40s  %-16s  cloned", res.Repo, orDash(res.Branch))
	default:
		return fmt.Sprintf("%-40s  %-16s  %s", res.Repo, orDash(res.Branch), res.Action)
	}
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return orDash(sha)
}

func runReposSync(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs, opts := newReposSyncFlagSet(stderr)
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

	repos, err := discoverTargetRepos(opts.commonReposOptions, stdin, true)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	results := runParallelRepos(ctx, repos, opts.jobs, func(runCtx context.Context, repo discoveredRepo) repoSyncResult {
		res := syncOneRepo(runCtx, opts.timeout, opts.trust, repo)
		if opts.failFast && res.Action == "error" {
			cancel()
		}
		return res
	})

	errorCount := 0
	for _, res := range results {
		if res.Action == "error" {
			errorCount++
		}
	}

	if opts.jsonOut {
		data, err := json.Marshal(results)
		if err != nil {
			return fmt.Errorf("marshal sync JSON: %w", err)
		}
		if _, err := fmt.Fprintf(stdout, "%s\n", data); err != nil {
			return err
		}
	} else {
		for _, res := range results {
			if _, err := fmt.Fprintln(stdout, formatRepoSyncLine(res)); err != nil {
				return err
			}
		}
	}

	if errorCount > 0 {
		return fmt.Errorf("%d repository sync(s) failed", errorCount)
	}
	return nil
}

func randomSandboxName() (string, error) {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate random worktree name: %w", err)
	}
	return "sandbox-" + hex.EncodeToString(b[:]), nil
}

func validateReposWorktreeName(name string) error {
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, " \t\r\n\x00\\") {
		return fmt.Errorf("invalid worktree name %q", name)
	}
	if name == "." || name == ".." || strings.Contains(name, "..") {
		return fmt.Errorf("invalid worktree name %q", name)
	}
	dirName := strings.ReplaceAll(name, "/", "-")
	if dirName == "" || dirName == "." || dirName == ".." || strings.HasPrefix(dirName, ".") {
		return fmt.Errorf("invalid worktree name %q", name)
	}
	r := gitcmd.NewIsolated(os.TempDir(), io.Discard, io.Discard)
	if err := r.Command("check-ref-format", "--branch", name).Run(); err != nil {
		if _, isExit := errors.AsType[*exec.ExitError](err); isExit {
			return fmt.Errorf("invalid git branch name %q", name)
		}
		return fmt.Errorf("run git check-ref-format for %q: %w", name, err)
	}
	return nil
}

func printReposWTUsage(w io.Writer) {
	fmt.Fprintf(w, "Usage: git x repos wt <subcommand> [options]\n\n")
	fmt.Fprintf(w, "Create named worktrees across repositories in parallel.\n\n")
	fmt.Fprintf(w, "Subcommands:\n")
	fmt.Fprintf(w, "  %-12s%s\n", "add", "Create a worktree from each repository's remote default branch in parallel")
}

func runReposWT(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printReposWTUsage(stderr)
		return flag.ErrHelp
	}
	subcmd := args[0]
	rest := args[1:]
	switch subcmd {
	case "-h", "--help":
		printReposWTUsage(stderr)
		return flag.ErrHelp
	case "help":
		printReposWTUsage(stdout)
		return nil
	case "add":
		return runReposWTAdd(rest, stdin, stdout, stderr)
	default:
		printReposWTUsage(stderr)
		return fmt.Errorf("unknown repos wt subcommand: %s", subcmd)
	}
}

type repoWTAddResult struct {
	Repo     string `json:"repo"`
	Worktree string `json:"worktree,omitzero"`
	Branch   string `json:"branch,omitzero"`
	Action   string `json:"action"`
	Head     string `json:"head,omitzero"`
	Error    string `json:"error,omitzero"`
}

func wtAddOneRepo(parentCtx context.Context, timeout time.Duration, branchName string, trust bool, repo discoveredRepo) repoWTAddResult {
	if err := parentCtx.Err(); err != nil {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "skipped",
			Error:  err.Error(),
		}
	}

	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	gitDir := filepath.Join(repo.dir, ".git")
	if _, statErr := os.Stat(gitDir); os.IsNotExist(statErr) {
		if repo.cloneURL == "" {
			return repoWTAddResult{
				Repo:   repo.name,
				Branch: branchName,
				Action: "error",
				Error:  "repository not found locally and has no clone URL",
			}
		}
		if err := os.MkdirAll(repo.dir, 0o755); err != nil {
			return repoWTAddResult{
				Repo:   repo.name,
				Branch: branchName,
				Action: "error",
				Error:  fmt.Sprintf("create repository directory %s: %v", repo.dir, err),
			}
		}
		if _, err := runGitIsolatedContext(ctx, timeout, "", "clone", "--bare", "--", repo.cloneURL, gitDir); err != nil {
			_ = os.Remove(repo.dir)
			return repoWTAddResult{
				Repo:   repo.name,
				Branch: branchName,
				Action: "error",
				Error:  err.Error(),
			}
		}
		if _, err := runGitIsolatedContext(ctx, timeout, repo.dir, "config", "set", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*"); err != nil {
			return repoWTAddResult{
				Repo:   repo.name,
				Branch: branchName,
				Action: "error",
				Error:  err.Error(),
			}
		}
		if _, err := runGitIsolatedContext(ctx, timeout, repo.dir, "fetch", "--quiet", "origin"); err != nil {
			return repoWTAddResult{
				Repo:   repo.name,
				Branch: branchName,
				Action: "error",
				Error:  err.Error(),
			}
		}
		_, _ = runGitIsolatedContext(ctx, timeout, repo.dir, "remote", "set-head", "origin", "--auto")
	} else if statErr != nil {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  statErr.Error(),
		}
	}

	probe := gitcmd.NewIsolated(repo.dir, io.Discard, io.Discard)
	commonDir, err := probe.Output("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  "not inside a git repository",
		}
	}
	commonDir = filepath.Clean(commonDir)
	commonRunner := gitcmd.NewIsolated(commonDir, io.Discard, io.Discard)

	isBareStr, err := commonRunner.Output("rev-parse", "--is-bare-repository")
	if err != nil {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  err.Error(),
		}
	}
	isBare := isBareStr == "true"

	remote, err := detectUpstreamRemote(commonRunner)
	if err != nil {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  err.Error(),
		}
	}

	if _, err := runGitIsolatedContext(ctx, timeout, commonDir, "remote", "update", remote, "--prune"); err != nil {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  err.Error(),
		}
	}

	wts, err := gitcmd.ListWorktrees(commonRunner)
	if err != nil {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  err.Error(),
		}
	}
	for _, wt := range wts {
		if wt.Branch == branchName {
			return repoWTAddResult{
				Repo:     repo.name,
				Worktree: wt.Path,
				Branch:   wt.Branch,
				Action:   "existing",
				Head:     wt.Head,
			}
		}
	}

	if commonRunner.Ok("show-ref", "--verify", "--quiet", "refs/heads/"+branchName) {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  fmt.Sprintf("branch %q already exists without an active worktree", branchName),
		}
	}

	defaultBranch, err := gitcmd.DetectDefaultBranch(commonRunner, commonDir, isBare)
	if err != nil {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  err.Error(),
		}
	}

	remoteRef := "refs/remotes/" + remote + "/" + defaultBranch
	if !commonRunner.Ok("show-ref", "--verify", "--quiet", remoteRef) {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  fmt.Sprintf("remote default branch %s/%s not found", remote, defaultBranch),
		}
	}

	dirName := strings.ReplaceAll(branchName, "/", "-")
	targetDir := filepath.Join(repo.dir, dirName)
	if !isSameOrInside(repo.dir, targetDir) {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  fmt.Sprintf("worktree path %s escapes repository directory", targetDir),
		}
	}
	if _, err := os.Stat(targetDir); err == nil {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  fmt.Sprintf("target worktree path already exists: %s", targetDir),
		}
	} else if !os.IsNotExist(err) {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  err.Error(),
		}
	}

	if _, err := runGitIsolatedContext(ctx, timeout, commonDir, "worktree", "add", "-b", branchName, "--", targetDir, remote+"/"+defaultBranch); err != nil {
		return repoWTAddResult{
			Repo:   repo.name,
			Branch: branchName,
			Action: "error",
			Error:  err.Error(),
		}
	}

	if trust {
		var direnvErr bytes.Buffer
		if err := allowDirenvIfTrusted(targetDir, true, &direnvErr); err != nil {
			return repoWTAddResult{
				Repo:     repo.name,
				Worktree: targetDir,
				Branch:   branchName,
				Action:   "error",
				Error:    err.Error(),
			}
		}
	}

	head, _ := runGitIsolatedContext(ctx, timeout, targetDir, "rev-parse", "HEAD")
	return repoWTAddResult{
		Repo:     repo.name,
		Worktree: targetDir,
		Branch:   branchName,
		Action:   "created",
		Head:     head,
	}
}

func formatRepoWTAddLine(res repoWTAddResult) string {
	switch res.Action {
	case "error", "skipped":
		return fmt.Sprintf("%-40s  %-24s  %s: %s", res.Repo, orDash(res.Branch), res.Action, res.Error)
	default:
		if res.Head != "" {
			return fmt.Sprintf("%-40s  %-24s  %s (%s)", res.Repo, orDash(res.Branch), res.Action, shortSHA(res.Head))
		}
		return fmt.Sprintf("%-40s  %-24s  %s", res.Repo, orDash(res.Branch), res.Action)
	}
}

func runReposWTAdd(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs, opts := newReposWTAddFlagSet(stderr)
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

	branchName := opts.name
	if branchName == "" {
		var err error
		branchName, err = randomSandboxName()
		if err != nil {
			return err
		}
	}
	if err := validateReposWorktreeName(branchName); err != nil {
		return err
	}

	repos, err := discoverTargetRepos(opts.commonReposOptions, stdin, true)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	results := runParallelRepos(ctx, repos, opts.jobs, func(runCtx context.Context, repo discoveredRepo) repoWTAddResult {
		res := wtAddOneRepo(runCtx, opts.timeout, branchName, opts.trust, repo)
		if opts.failFast && res.Action == "error" {
			cancel()
		}
		return res
	})

	errorCount := 0
	for _, res := range results {
		if res.Action == "error" {
			errorCount++
		}
	}

	if opts.jsonOut {
		data, err := json.Marshal(results)
		if err != nil {
			return fmt.Errorf("marshal wt add JSON: %w", err)
		}
		if _, err := fmt.Fprintf(stdout, "%s\n", data); err != nil {
			return err
		}
	} else {
		for _, res := range results {
			if _, err := fmt.Fprintln(stdout, formatRepoWTAddLine(res)); err != nil {
				return err
			}
		}
	}

	if errorCount > 0 {
		return fmt.Errorf("%d repository worktree creation(s) failed", errorCount)
	}
	return nil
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

func runOneRepoExec(parentCtx context.Context, opts reposExecOptions, repo discoveredRepo, argv []string) repoExecResult {
	if err := parentCtx.Err(); err != nil {
		return repoExecResult{
			Repo:     repo.name,
			Skipped:  true,
			ExitCode: -1,
			Error:    err.Error(),
		}
	}

	target, err := resolveTargetWorktree(repo.dir, opts.worktree, true)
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

	ctx, cancel := context.WithTimeout(parentCtx, opts.timeout)
	defer cancel()

	if opts.dirtyOnly {
		st, err := inspectWorktreeStatus(ctx, opts.timeout, target.path)
		if err != nil {
			return repoExecResult{
				Repo:     repo.name,
				Worktree: target.path,
				Branch:   target.branch,
				ExitCode: -1,
				Error:    err.Error(),
			}
		}
		if st.changed == 0 && st.untracked == 0 {
			return repoExecResult{
				Repo:     repo.name,
				Worktree: target.path,
				Branch:   target.branch,
				Skipped:  true,
				ExitCode: 0,
				Error:    "repository is clean",
			}
		}
	}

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
			errMsg = fmt.Sprintf("timed out after %s", opts.timeout)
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

func runReposExec(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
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

	repos, err := discoverTargetRepos(opts.commonReposOptions, stdin, false)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	results := runParallelRepos(ctx, repos, opts.jobs, func(runCtx context.Context, repo discoveredRepo) repoExecResult {
		res := runOneRepoExec(runCtx, *opts, repo, argv)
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
			} else if !res.Skipped && res.ExitCode != 0 && res.Error != "" {
				_, _ = fmt.Fprintln(stderr, res.Error)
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

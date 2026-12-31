//go:build integration

package main

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test User",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test User",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
}

func createCleanBareTestRepo(t *testing.T, root, host, owner, repo string, withWorktree bool) (repoDir, defaultWT string) {
	t.Helper()
	repoDir = filepath.Join(root, host, owner, repo)
	gitDir := filepath.Join(repoDir, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", gitDir, err)
	}
	runTestGit(t, gitDir, "init", "--bare", "--initial-branch=main")

	if !withWorktree {
		return repoDir, ""
	}

	seed := t.TempDir()
	runTestGit(t, seed, "init", "--initial-branch=main")
	writeTestFile(t, filepath.Join(seed, "README.md"), "# "+repo+"\n")
	runTestGit(t, seed, "add", "README.md")
	runTestGit(t, seed, "commit", "-m", "initial commit")
	runTestGit(t, seed, "remote", "add", "origin", gitDir)
	runTestGit(t, seed, "push", "origin", "main")

	defaultWT = filepath.Join(repoDir, "main")
	runTestGit(t, gitDir, "worktree", "add", defaultWT, "main")
	return repoDir, defaultWT
}

func TestReposStatusAndIsolation(t *testing.T) {
	isolateEnv(t)
	root := t.TempDir()
	t.Setenv("GIT_X_ROOT", root)

	_, _ = createCleanBareTestRepo(t, root, "github.com", "org", "alpha-clean", true)
	_, dirtyWT := createCleanBareTestRepo(t, root, "github.com", "org", "beta-dirty", true)
	_, _ = createCleanBareTestRepo(t, root, "github.com", "org", "gamma-bare", false)
	writeTestFile(t, filepath.Join(dirtyWT, "untracked.txt"), "hello\n")

	// Inject stale repo-binding env vars pointing at another repo to verify isolation.
	poisonDir, _ := createCleanBareTestRepo(t, t.TempDir(), "github.com", "other", "poison", true)
	t.Setenv("GIT_DIR", filepath.Join(poisonDir, ".git"))
	t.Setenv("GIT_WORK_TREE", filepath.Join(poisonDir, "main"))

	var stdout, stderr bytes.Buffer
	if err := runGitX([]string{"repos", "status", "--json"}, nil, &stdout, &stderr); err != nil {
		t.Fatalf("repos status failed: %v\nstderr: %s", err, stderr.String())
	}

	var results []repoStatusResult
	if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
		t.Fatalf("unmarshal status JSON: %v\nstdout: %s", err, stdout.String())
	}
	if len(results) != 3 {
		t.Fatalf("got %d results, want 3: %+v", len(results), results)
	}
	if results[0].Repo != "github.com/org/alpha-clean" || results[0].State != "clean" {
		t.Fatalf("unexpected alpha result: %+v", results[0])
	}
	if results[1].Repo != "github.com/org/beta-dirty" || results[1].State != "dirty" || results[1].Untracked != 1 {
		t.Fatalf("unexpected beta result: %+v", results[1])
	}
	if results[2].Repo != "github.com/org/gamma-bare" || results[2].State != "bare" {
		t.Fatalf("unexpected gamma result: %+v", results[2])
	}

	stdout.Reset()
	stderr.Reset()
	if err := runGitX([]string{"repos", "status", "--dirty", "--json"}, nil, &stdout, &stderr); err != nil {
		t.Fatalf("repos status --dirty failed: %v\nstderr: %s", err, stderr.String())
	}
	var dirtyResults []repoStatusResult
	if err := json.Unmarshal(stdout.Bytes(), &dirtyResults); err != nil {
		t.Fatalf("unmarshal dirty JSON: %v", err)
	}
	if len(dirtyResults) != 1 || dirtyResults[0].Repo != "github.com/org/beta-dirty" {
		t.Fatalf("unexpected --dirty results: %+v", dirtyResults)
	}
}

func TestReposExecConfigTimeoutAndFailFast(t *testing.T) {
	isolateEnv(t)
	root := t.TempDir()
	t.Setenv("GIT_X_ROOT", root)

	_, wtA := createCleanBareTestRepo(t, root, "github.com", "org", "a-repo", true)
	_, _ = createCleanBareTestRepo(t, root, "github.com", "org", "b-repo", true)
	_, _ = createCleanBareTestRepo(t, root, "github.com", "org", "c-bare", false)

	var stdout, stderr bytes.Buffer
	err := runGitX([]string{"repos", "exec", "--jobs", "2", "--", "pwd"}, nil, &stdout, &stderr)
	if err != nil {
		t.Fatalf("repos exec pwd failed: %v\nstderr: %s", err, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "==> github.com/org/a-repo (main)\n"+wtA) {
		t.Fatalf("missing a-repo worktree path in output:\n%s", out)
	}
	if !strings.Contains(out, "[skipped: bare repository has no active worktree]") {
		t.Fatalf("missing bare skip marker in output:\n%s", out)
	}

	cfgPath := filepath.Join(t.TempDir(), "repos.json")
	writeTestFile(t, cfgPath, `{"repos": ["github.com/org/a-repo"]}`)
	stdout.Reset()
	stderr.Reset()
	if err := runGitX([]string{"repos", "exec", "--config", cfgPath, "--json", "--", "git", "rev-parse", "--abbrev-ref", "HEAD"}, nil, &stdout, &stderr); err != nil {
		t.Fatalf("repos exec --config failed: %v\nstderr: %s", err, stderr.String())
	}
	var execResults []repoExecResult
	if err := json.Unmarshal(stdout.Bytes(), &execResults); err != nil {
		t.Fatalf("unmarshal exec JSON: %v", err)
	}
	if len(execResults) != 1 || strings.TrimSpace(execResults[0].Stdout) != "main" {
		t.Fatalf("unexpected exec --config results: %+v", execResults)
	}

	// Timeout enforcement
	stdout.Reset()
	stderr.Reset()
	err = runGitX([]string{"repos", "exec", "--config", cfgPath, "--timeout", "100ms", "--json", "--", "sleep", "5"}, nil, &stdout, &stderr)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if err := json.Unmarshal(stdout.Bytes(), &execResults); err != nil {
		t.Fatalf("unmarshal timeout JSON: %v", err)
	}
	if !strings.Contains(execResults[0].Error, "timed out") {
		t.Fatalf("expected timeout message, got %+v", execResults[0])
	}

	// Fail-fast stops remaining jobs when run sequentially.
	stdout.Reset()
	stderr.Reset()
	err = runGitX([]string{"repos", "exec", "--jobs", "1", "--fail-fast", "--json", "--", "sh", "-c", "exit 7"}, nil, &stdout, &stderr)
	if err == nil {
		t.Fatal("expected failure from exit 7")
	}
	if err := json.Unmarshal(stdout.Bytes(), &execResults); err != nil {
		t.Fatalf("unmarshal fail-fast JSON: %v", err)
	}
	if len(execResults) != 3 || execResults[0].ExitCode != 7 || !execResults[1].Skipped {
		t.Fatalf("expected first fail and second skipped, got %+v", execResults)
	}
}

func TestReposExecDirtyAndFailClosedDefaultBranch(t *testing.T) {
	isolateEnv(t)
	root := t.TempDir()
	t.Setenv("GIT_X_ROOT", root)

	_, cleanWT := createCleanBareTestRepo(t, root, "github.com", "org", "a-clean", true)
	_, dirtyWT := createCleanBareTestRepo(t, root, "github.com", "org", "b-dirty", true)
	writeTestFile(t, filepath.Join(dirtyWT, "change.txt"), "dirty\n")

	// Repo with only a feature branch worktree (no default branch worktree).
	featRepoDir, featMainWT := createCleanBareTestRepo(t, root, "github.com", "org", "c-feature-only", true)
	featGitDir := filepath.Join(featRepoDir, ".git")
	runTestGit(t, featGitDir, "worktree", "add", "-b", "feat/topic", filepath.Join(featRepoDir, "feat-topic"), "main")
	runTestGit(t, featGitDir, "worktree", "remove", featMainWT)

	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader(`{"repos": ["org/a-clean", "org/b-dirty"]}`)
	if err := runGitX([]string{"repos", "exec", "--config", "-", "--dirty", "--json", "--", "pwd"}, stdin, &stdout, &stderr); err != nil {
		t.Fatalf("repos exec --dirty failed: %v\nstderr: %s", err, stderr.String())
	}
	var execResults []repoExecResult
	if err := json.Unmarshal(stdout.Bytes(), &execResults); err != nil {
		t.Fatalf("unmarshal exec JSON: %v", err)
	}
	if len(execResults) != 2 {
		t.Fatalf("got %d results, want 2", len(execResults))
	}
	if !execResults[0].Skipped || execResults[0].Worktree != cleanWT || execResults[0].ExitCode != 0 {
		t.Fatalf("expected clean repo to be skipped, got %+v", execResults[0])
	}
	if execResults[1].Skipped || strings.TrimSpace(execResults[1].Stdout) != dirtyWT {
		t.Fatalf("expected dirty repo to execute pwd, got %+v", execResults[1])
	}

	// Exec must fail closed instead of falling back to an unrelated feature branch worktree.
	stdout.Reset()
	stderr.Reset()
	stdin = strings.NewReader(`{"repos": ["org/c-feature-only"]}`)
	err := runGitX([]string{"repos", "exec", "--config", "-", "--json", "--", "pwd"}, stdin, &stdout, &stderr)
	if err == nil {
		t.Fatal("expected error when default branch worktree is missing")
	}
	if err := json.Unmarshal(stdout.Bytes(), &execResults); err != nil {
		t.Fatalf("unmarshal fail-closed JSON: %v", err)
	}
	if len(execResults) != 1 || !strings.Contains(execResults[0].Error, `default branch "main" has no active worktree`) {
		t.Fatalf("expected default branch missing error, got %+v", execResults)
	}
}

func TestReposSyncClonesRefreshesAndProtectsDirty(t *testing.T) {
	isolateEnv(t)
	root := t.TempDir()
	t.Setenv("GIT_X_ROOT", root)

	remoteA := setupInitSeedRepo(t, "main", false)
	remoteB := setupInitSeedRepo(t, "main", false)

	cfgPath := filepath.Join(t.TempDir(), "gitconfig")
	cfgContent := fmt.Sprintf(`[url %q]
	insteadOf = https://github.com/org/alpha.git
[url %q]
	insteadOf = https://github.com/org/beta.git
`, remoteA, remoteB)
	writeTestFile(t, cfgPath, cfgContent)
	t.Setenv("GIT_CONFIG_GLOBAL", cfgPath)

	// 1. Sync clones both missing repositories in parallel from stdin config using owner/repo specs.
	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader(`{"repos": ["org/alpha", "org/beta"]}`)
	if err := runGitX([]string{"repos", "sync", "--config", "-", "--jobs", "2", "--json"}, stdin, &stdout, &stderr); err != nil {
		t.Fatalf("initial repos sync failed: %v\nstderr: %s", err, stderr.String())
	}
	var results []repoSyncResult
	if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
		t.Fatalf("unmarshal sync JSON: %v", err)
	}
	if len(results) != 2 || results[0].Action != "cloned" || results[1].Action != "cloned" {
		t.Fatalf("expected both repos cloned, got %+v", results)
	}

	// 2. Commit a new change directly in remoteA and dirty beta's local worktree.
	writeTestFile(t, filepath.Join(remoteA, "new.txt"), "upstream update\n")
	runTestGit(t, remoteA, "add", "new.txt")
	runTestGit(t, remoteA, "commit", "-m", "upstream commit")
	newHead := strings.TrimSpace(runGit(t, remoteA, "rev-parse", "HEAD"))

	writeTestFile(t, filepath.Join(results[1].Worktree, "local.txt"), "uncommitted\n")

	// 3. Re-running sync fast-forwards alpha and fails closed on dirty beta.
	stdout.Reset()
	stderr.Reset()
	stdin = strings.NewReader(`{"repos": ["org/alpha", "org/beta"]}`)
	err := runGitX([]string{"repos", "sync", "--config", "-", "--jobs", "2", "--json"}, stdin, &stdout, &stderr)
	if err == nil {
		t.Fatal("expected sync error for dirty beta worktree")
	}
	if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
		t.Fatalf("unmarshal second sync JSON: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	if results[0].Action != "updated" || results[0].After != newHead || results[0].Before == results[0].After {
		t.Fatalf("expected alpha updated to %s, got %+v", newHead, results[0])
	}
	if results[1].Action != "error" || !strings.Contains(results[1].Error, "dirty") {
		t.Fatalf("expected dirty error for beta, got %+v", results[1])
	}

	// 4. Clean sync on up-to-date alpha reports up-to-date.
	stdout.Reset()
	stderr.Reset()
	stdin = strings.NewReader(`{"repos": ["org/alpha"]}`)
	if err := runGitX([]string{"repos", "sync", "--config", "-", "--json"}, stdin, &stdout, &stderr); err != nil {
		t.Fatalf("third repos sync failed: %v\nstderr: %s", err, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
		t.Fatalf("unmarshal third sync JSON: %v", err)
	}
	if len(results) != 1 || results[0].Action != "up-to-date" || results[0].After != newHead {
		t.Fatalf("expected alpha up-to-date at %s, got %+v", newHead, results[0])
	}
}

func TestReposWTAddAndWorktreeTargeting(t *testing.T) {
	isolateEnv(t)
	root := t.TempDir()
	t.Setenv("GIT_X_ROOT", root)

	remoteA := setupInitSeedRepo(t, "main", false)
	remoteB := setupInitSeedRepo(t, "main", false)

	cfgPath := filepath.Join(t.TempDir(), "gitconfig")
	cfgContent := fmt.Sprintf(`[url %q]
	insteadOf = https://github.com/org/alpha.git
[url %q]
	insteadOf = https://github.com/org/beta.git
`, remoteA, remoteB)
	writeTestFile(t, cfgPath, cfgContent)
	t.Setenv("GIT_CONFIG_GLOBAL", cfgPath)

	// Pre-clone alpha and leave its main worktree dirty to verify wt add does not touch main.
	var stdout, stderr bytes.Buffer
	if err := runGitX([]string{"repos", "sync", "--config", "-", "--json"}, strings.NewReader(`{"repos": ["org/alpha"]}`), &stdout, &stderr); err != nil {
		t.Fatalf("pre-sync alpha failed: %v\nstderr: %s", err, stderr.String())
	}
	alphaMainWT := filepath.Join(root, "github.com", "org", "alpha", "main")
	writeTestFile(t, filepath.Join(alphaMainWT, "wip.txt"), "dirty main\n")

	// Push an upstream commit to remoteA after pre-sync.
	writeTestFile(t, filepath.Join(remoteA, "fresh.txt"), "fresh\n")
	runTestGit(t, remoteA, "add", "fresh.txt")
	runTestGit(t, remoteA, "commit", "-m", "fresh upstream commit")
	freshHead := strings.TrimSpace(runGit(t, remoteA, "rev-parse", "HEAD"))

	// Create named worktree across existing dirty-main alpha and missing beta.
	stdout.Reset()
	stderr.Reset()
	stdin := strings.NewReader(`{"repos": ["org/alpha", "org/beta"]}`)
	if err := runGitX([]string{"repos", "wt", "add", "--config", "-", "--name", "apply-workflows-abc1234", "--jobs", "2", "--json"}, stdin, &stdout, &stderr); err != nil {
		t.Fatalf("repos wt add failed: %v\nstderr: %s", err, stderr.String())
	}
	var wtResults []repoWTAddResult
	if err := json.Unmarshal(stdout.Bytes(), &wtResults); err != nil {
		t.Fatalf("unmarshal wt add JSON: %v", err)
	}
	if len(wtResults) != 2 {
		t.Fatalf("got %d wt results, want 2", len(wtResults))
	}
	if wtResults[0].Action != "created" || wtResults[0].Head != freshHead || wtResults[0].Branch != "apply-workflows-abc1234" {
		t.Fatalf("unexpected alpha wt add result: %+v", wtResults[0])
	}
	if wtResults[1].Action != "created" || wtResults[1].Branch != "apply-workflows-abc1234" {
		t.Fatalf("unexpected beta wt add result: %+v", wtResults[1])
	}

	// Re-running wt add with the same name is idempotent (existing).
	stdout.Reset()
	stderr.Reset()
	stdin = strings.NewReader(`{"repos": ["org/alpha"]}`)
	if err := runGitX([]string{"repos", "wt", "add", "--config", "-", "--name", "apply-workflows-abc1234", "--json"}, stdin, &stdout, &stderr); err != nil {
		t.Fatalf("repeat repos wt add failed: %v\nstderr: %s", err, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &wtResults); err != nil {
		t.Fatalf("unmarshal repeat wt add JSON: %v", err)
	}
	if len(wtResults) != 1 || wtResults[0].Action != "existing" {
		t.Fatalf("expected existing on repeat wt add, got %+v", wtResults)
	}

	// Dirty only alpha's named worktree and verify status/exec --worktree --dirty target strictly that worktree.
	writeTestFile(t, filepath.Join(wtResults[0].Worktree, "edit.txt"), "rollout edit\n")

	stdout.Reset()
	stderr.Reset()
	stdin = strings.NewReader(`{"repos": ["org/alpha", "org/beta"]}`)
	if err := runGitX([]string{"repos", "exec", "--config", "-", "--worktree", "apply-workflows-abc1234", "--dirty", "--json", "--", "pwd"}, stdin, &stdout, &stderr); err != nil {
		t.Fatalf("repos exec --worktree --dirty failed: %v\nstderr: %s", err, stderr.String())
	}
	var execResults []repoExecResult
	if err := json.Unmarshal(stdout.Bytes(), &execResults); err != nil {
		t.Fatalf("unmarshal exec JSON: %v", err)
	}
	if len(execResults) != 2 || execResults[0].Skipped || strings.TrimSpace(execResults[0].Stdout) != wtResults[0].Worktree || !execResults[1].Skipped {
		t.Fatalf("unexpected --worktree --dirty exec results: %+v", execResults)
	}

	// Omitting --name generates a random sandbox-<6-hex> branch/worktree name.
	stdout.Reset()
	stderr.Reset()
	stdin = strings.NewReader(`{"repos": ["org/beta"]}`)
	if err := runGitX([]string{"repos", "wt", "add", "--config", "-", "--json"}, stdin, &stdout, &stderr); err != nil {
		t.Fatalf("random-name repos wt add failed: %v\nstderr: %s", err, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &wtResults); err != nil {
		t.Fatalf("unmarshal random wt add JSON: %v", err)
	}
	if len(wtResults) != 1 || wtResults[0].Action != "created" || !strings.HasPrefix(wtResults[0].Branch, "sandbox-") || len(wtResults[0].Branch) != len("sandbox-")+6 {
		t.Fatalf("expected sandbox-<6-hex> random worktree name, got %+v", wtResults)
	}

	// Targeting a nonexistent --worktree must fail closed.
	stdout.Reset()
	stderr.Reset()
	stdin = strings.NewReader(`{"repos": ["org/alpha"]}`)
	if err := runGitX([]string{"repos", "exec", "--config", "-", "--worktree", "does-not-exist", "--json", "--", "pwd"}, stdin, &stdout, &stderr); err == nil {
		t.Fatal("expected error for missing --worktree")
	}
}

func TestValidateReposWorktreeName(t *testing.T) {
	for _, good := range []string{"sandbox-a1b2c3", "apply-workflows-2b1d707", "feat/rollout-123"} {
		if err := validateReposWorktreeName(good); err != nil {
			t.Fatalf("expected %q to be valid, got: %v", good, err)
		}
	}
	for _, bad := range []string{"", "-", "-flag", ".", "..", ".hidden", "a..b", "a b", "a\x00b", "bad~name", "bad:name"} {
		if err := validateReposWorktreeName(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}

	t.Setenv("PATH", t.TempDir())
	err := validateReposWorktreeName("sandbox-a1b2c3")
	if err == nil || !strings.Contains(err.Error(), "check-ref-format") {
		t.Fatalf("expected git execution error for missing git, got: %v", err)
	}
}

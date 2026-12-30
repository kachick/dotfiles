//go:build integration

package main

import (
	"bytes"
	"encoding/json/v2"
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

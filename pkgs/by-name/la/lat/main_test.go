package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestStripLeadingDotSlash(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "./dir", want: "dir"},
		{in: "././dir/sub", want: "dir/sub"},
		{in: "./", want: "."},
		{in: "./-flaglike", want: "./-flaglike"},
		{in: "plain", want: "plain"},
	}

	for _, tc := range tests {
		if got := stripLeadingDotSlash(tc.in); got != tc.want {
			t.Errorf("stripLeadingDotSlash(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildLaArgsWithRealGitRepo(t *testing.T) {
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "--quiet")

	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("dist/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"src", "dist"} {
		if err := os.MkdirAll(filepath.Join(repo, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	t.Chdir(repo)
	r := defaultRunner()

	t.Run("default cwd enables git-ignore and hides .git", func(t *testing.T) {
		got := buildLaArgs(nil, r)
		want := []string{"--git-ignore", "--ignore-glob=.git", "--tree"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("normalizes leading ./ on non-ignored dir", func(t *testing.T) {
		got := buildLaArgs([]string{"-L", "2", "./src"}, r)
		want := []string{"--git-ignore", "--ignore-glob=.git", "--tree", "-L", "2", "src"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("disables git-ignore when targeting an ignored dir", func(t *testing.T) {
		got := buildLaArgs([]string{"./dist"}, r)
		want := []string{"--ignore-glob=.git", "--tree", "dist"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("shows .git when explicitly requested", func(t *testing.T) {
		got := buildLaArgs([]string{"./.git/"}, r)
		want := []string{"--tree", ".git/"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

func TestBuildLaArgsOutsideGitRepo(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	got := buildLaArgs(nil, defaultRunner())
	want := []string{"--ignore-glob=.git", "--tree"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

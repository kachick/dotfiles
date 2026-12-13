package main

import (
	"strings"
	"testing"
)

func TestParseGitHubRepoURL(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{raw: "https://github.com/kachick/dotfiles.git", want: "kachick/dotfiles", ok: true},
		{raw: "https://github.com/kachick/dotfiles/", want: "kachick/dotfiles", ok: true},
		{raw: "git@github.com:kachick/dotfiles.git", want: "kachick/dotfiles", ok: true},
		{raw: "ssh://git@github.com/kachick/dotfiles.git", want: "kachick/dotfiles", ok: true},
		{raw: "https://gitlab.com/kachick/dotfiles.git", want: "", ok: false},
		{raw: "/tmp/local-seed", want: "", ok: false},
		{raw: "", want: "", ok: false},
	}

	for _, tc := range cases {
		got, ok := parseGitHubRepoURL(tc.raw)
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseGitHubRepoURL(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestLookupMergedBranchPRsWithFakeGH(t *testing.T) {
	isolateEnv(t)
	logPath := installFakeTool(t, "gh", `
if [ "$FAKE_GH_EXIT" = "1" ]; then
  echo "auth required" >&2
  exit 1
fi
if [ "$FAKE_GH_GQL_ERR" = "1" ]; then
  printf '{"data":{"repository":null},"errors":[{"message":"Could not resolve to a Repository"}]}\n'
  exit 0
fi
printf '{"data":{"repository":{"open0":{"nodes":[]},"merged0":{"nodes":[{"headRefOid":"abc123"}]},"open1":{"nodes":[{"headRefOid":"def456"}]},"merged1":{"nodes":[{"headRefOid":"def456"}]},"open2":{"nodes":[{"headRefOid":"999999"}]},"merged2":{"nodes":[{"headRefOid":"old789"}]}}}}\n'
`)

	prsByBranch, err := lookupMergedBranchPRs(t.TempDir(), "kachick/dotfiles", []string{"feat/demo", "feat/open", "bot-update-flake-lock"})
	if err != nil {
		t.Fatalf("lookupMergedBranchPRs failed: %v", err)
	}
	if len(prsByBranch["feat/demo"]) != 1 || prsByBranch["feat/demo"][0].HeadRefOid != "abc123" || prsByBranch["feat/demo"][0].State != "MERGED" {
		t.Fatalf("unexpected PRs for feat/demo: %+v", prsByBranch["feat/demo"])
	}
	if !shouldDeleteFromPRs("feat/demo", "abc123", prsByBranch["feat/demo"]) {
		t.Error("expected feat/demo to be deletable")
	}
	if shouldDeleteFromPRs("feat/open", "def456", prsByBranch["feat/open"]) {
		t.Error("expected feat/open with matching open headRefOid not to be deletable")
	}
	if !shouldDeleteFromPRs("bot-update-flake-lock", "old789", prsByBranch["bot-update-flake-lock"]) {
		t.Error("expected stale bot-update-flake-lock tip from an earlier merged PR to be deletable despite a newer open PR")
	}
	if shouldDeleteFromPRs("bot-update-flake-lock", "999999", prsByBranch["bot-update-flake-lock"]) {
		t.Error("expected active open PR tip not to be deletable")
	}
	if shouldDeleteFromPRs("feat/unknown-open", "abc123", []pullRequestInfo{
		{State: "OPEN", HeadRefName: "feat/unknown-open"},
		{State: "MERGED", HeadRefName: "feat/unknown-open", HeadRefOid: "abc123"},
	}) {
		t.Error("expected open PR with empty headRefOid to fail closed")
	}

	logged := readTestFile(t, logPath)
	for _, wantSubstr := range []string{"api graphql", "owner=kachick", "name=dotfiles", "b0=feat/demo", "b1=feat/open", "b2=bot-update-flake-lock"} {
		if !strings.Contains(logged, wantSubstr) {
			t.Errorf("gh args %q missing %q", logged, wantSubstr)
		}
	}

	t.Setenv("FAKE_GH_GQL_ERR", "1")
	if _, err := lookupMergedBranchPRs(t.TempDir(), "kachick/dotfiles", []string{"feat/demo"}); err == nil {
		t.Fatal("expected error when GraphQL returns errors, got nil")
	}

	t.Setenv("FAKE_GH_GQL_ERR", "")
	t.Setenv("FAKE_GH_EXIT", "1")
	if _, err := lookupMergedBranchPRs(t.TempDir(), "kachick/dotfiles", []string{"feat/demo"}); err == nil {
		t.Fatal("expected error when gh fails, got nil")
	}
}

package main

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHasPrompt(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{
			name: "starship prompt with cursor save/restore",
			raw:  "\r\n\x1b[34mdotfiles/main\x1b[0m \r\n\x1b[1;32m>\x1b[0m \x1b7\x1b8",
			want: true,
		},
		{
			name: "bare bash prompt",
			raw:  "bash-5.3$ ",
			want: true,
		},
		{
			name: "bare brush prompt",
			raw:  "brush-0.6$ ",
			want: true,
		},
		{
			name: "bare zsh prompt",
			raw:  "host% ",
			want: true,
		},
		{
			name: "nushell banner without prompt yet",
			raw:  "Welcome to Nushell\r\nStartup Time: 20ms\r\n",
			want: false,
		},
		{
			name: "nushell prompt after banner",
			raw:  "Welcome to Nushell\r\n~/work>",
			want: true,
		},
		{
			name: "osc window title only",
			raw:  "\x1b]0; dir > sub \x07",
			want: false,
		},
		{
			name: "empty output",
			raw:  "",
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasPrompt([]byte(tc.raw)); got != tc.want {
				t.Fatalf("hasPrompt(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestPrepareProbeEnv(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"TERM=dumb",
		"SHLVL=1",
		"ZELLIJ=0",
		"HERDR_ENV=1",
		"HERDR_WORKSPACE_ID=ws-123",
	}

	got := prepareProbeEnv(base, "")
	envMap := make(map[string]string, len(got))
	for _, kv := range got {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("invalid env entry %q", kv)
		}
		envMap[k] = v
	}

	if envMap["TERM"] != "xterm-256color" {
		t.Errorf("TERM = %q, want xterm-256color", envMap["TERM"])
	}
	if envMap["SHLVL"] != "2" {
		t.Errorf("SHLVL = %q, want 2", envMap["SHLVL"])
	}
	if v, ok := envMap["PROMPT_EOL_MARK"]; !ok || v != "" {
		t.Errorf("PROMPT_EOL_MARK = (%q, %v), want empty string set", v, ok)
	}
	if _, ok := envMap["XDG_CACHE_HOME"]; ok {
		t.Errorf("XDG_CACHE_HOME should not be set when cacheDir is empty")
	}
	for _, removed := range []string{"ZELLIJ", "HERDR_ENV", "HERDR_WORKSPACE_ID"} {
		if _, ok := envMap[removed]; ok {
			t.Errorf("%s should be removed", removed)
		}
	}
}

func TestPrepareProbeEnvPreservesRealTermAndHighShlvl(t *testing.T) {
	got := prepareProbeEnv([]string{"TERM=xterm-ghostty", "SHLVL=4", "XDG_CACHE_HOME=/home/user/.cache"}, "")
	if !slices.Contains(got, "TERM=xterm-ghostty") {
		t.Errorf("TERM was overwritten: %v", got)
	}
	if !slices.Contains(got, "SHLVL=4") {
		t.Errorf("SHLVL was overwritten: %v", got)
	}
	if !slices.Contains(got, "XDG_CACHE_HOME=/home/user/.cache") {
		t.Errorf("XDG_CACHE_HOME was overwritten: %v", got)
	}
}

func TestPrepareProbeEnvOverridesCacheDir(t *testing.T) {
	gotExisting := prepareProbeEnv([]string{"XDG_CACHE_HOME=/home/user/.cache"}, "/tmp/cold")
	if !slices.Contains(gotExisting, "XDG_CACHE_HOME=/tmp/cold") {
		t.Errorf("existing XDG_CACHE_HOME was not overridden: %v", gotExisting)
	}
	if slices.Contains(gotExisting, "XDG_CACHE_HOME=/home/user/.cache") {
		t.Errorf("old XDG_CACHE_HOME remained: %v", gotExisting)
	}

	gotAdded := prepareProbeEnv([]string{"PATH=/usr/bin"}, "/tmp/cold")
	if !slices.Contains(gotAdded, "XDG_CACHE_HOME=/tmp/cold") {
		t.Errorf("XDG_CACHE_HOME was not added: %v", gotAdded)
	}
}

func TestDefaultBenchCases(t *testing.T) {
	defaultCases := defaultBenchCases(false)
	wantDefaultNames := []string{
		"zsh (interactive, cached)",
		"bash (interactive, cached)",
		"brush (interactive, cached)",
		"nu (interactive, cached)",
	}
	if len(defaultCases) != len(wantDefaultNames) {
		t.Fatalf("default case count = %d, want %d", len(defaultCases), len(wantDefaultNames))
	}
	for i, want := range wantDefaultNames {
		if defaultCases[i].name != want {
			t.Errorf("defaultCases[%d].name = %q, want %q", i, defaultCases[i].name, want)
		}
		if defaultCases[i].coldCache {
			t.Errorf("defaultCases[%d].coldCache = true, want false", i)
		}
	}

	allCases := defaultBenchCases(true)
	wantAll := []struct {
		name      string
		coldCache bool
	}{
		{"zsh (interactive, cached)", false},
		{"zsh (interactive, cold-cache)", true},
		{"zsh (no-rc)", false},
		{"bash (interactive, cached)", false},
		{"bash (interactive, cold-cache)", true},
		{"bash (no-rc)", false},
		{"brush (interactive, cached)", false},
		{"brush (interactive, cold-cache)", true},
		{"brush (no-rc)", false},
		{"nu (interactive, cached)", false},
		{"nu (interactive, cold-cache)", true},
		{"nu (no-rc)", false},
	}
	if len(allCases) != len(wantAll) {
		t.Fatalf("all case count = %d, want %d", len(allCases), len(wantAll))
	}
	for i, want := range wantAll {
		if allCases[i].name != want.name || allCases[i].coldCache != want.coldCache {
			t.Errorf("allCases[%d] = (%q, cold=%v), want (%q, cold=%v)", i, allCases[i].name, allCases[i].coldCache, want.name, want.coldCache)
		}
	}
}

func TestParseRunnerArgs(t *testing.T) {
	includeAll, rest := parseRunnerArgs([]string{"--runs", "5", "--all", "--style", "basic"})
	if !includeAll {
		t.Fatal("includeAll = false, want true")
	}
	if want := []string{"--runs", "5", "--style", "basic"}; !slices.Equal(rest, want) {
		t.Fatalf("rest = %v, want %v", rest, want)
	}

	includeAll, rest = parseRunnerArgs([]string{"--runs", "5", "--", "--all"})
	if includeAll {
		t.Fatal("includeAll = true after --, want false")
	}
	if want := []string{"--runs", "5", "--", "--all"}; !slices.Equal(rest, want) {
		t.Fatalf("rest = %v, want %v", rest, want)
	}
}

func TestBuildHyperfineArgsRespectsUserOverrides(t *testing.T) {
	cases := []benchCase{
		{name: "bash", cmd: []string{"bash", "--norc", "-i"}},
		{name: "zsh (interactive, cold-cache)", cmd: []string{"zsh", "--interactive"}, coldCache: true},
	}

	gotDefault := buildHyperfineArgs("/bin/bench_shells", nil, cases)
	wantDefault := []string{
		"--warmup", "3",
		"--runs", "10",
		"--shell", "none",
		"--command-name", "bash",
		"'/bin/bench_shells' --probe -- 'bash' '--norc' '-i'",
		"--command-name", "zsh (interactive, cold-cache)",
		"'/bin/bench_shells' --probe --cold-cache -- 'zsh' '--interactive'",
	}
	if !slices.Equal(gotDefault, wantDefault) {
		t.Fatalf("default args mismatch:\ngot:  %v\nwant: %v", gotDefault, wantDefault)
	}

	gotOverride := buildHyperfineArgs("/bin/bench_shells", []string{"--runs", "5", "--warmup=1", "--style", "basic"}, cases[:1])
	wantOverride := []string{
		"--shell", "none",
		"--runs", "5",
		"--warmup=1",
		"--style", "basic",
		"--command-name", "bash",
		"'/bin/bench_shells' --probe -- 'bash' '--norc' '-i'",
	}
	if !slices.Equal(gotOverride, wantOverride) {
		t.Fatalf("override args mismatch:\ngot:  %v\nwant: %v", gotOverride, wantOverride)
	}
}

func TestProbeShellPTY(t *testing.T) {
	if _, err := os.Stat("/dev/ptmx"); err != nil {
		t.Skipf("/dev/ptmx unavailable: %v", err)
	}

	if err := probeShell([]string{"bash", "--norc", "--noprofile", "-i"}, 5*time.Second, false); err != nil {
		t.Fatalf("probeShell(bash) failed: %v", err)
	}

	if err := probeShell([]string{"bash", "--norc", "--noprofile", "-i"}, 5*time.Second, true); err != nil {
		t.Fatalf("probeShell(bash, coldCache) failed: %v", err)
	}

	if err := probeShell([]string{"bash", "--norc", "--noprofile", "-c", "exit 1"}, 5*time.Second, false); err == nil {
		t.Fatal("probeShell should fail when shell exits before printing a prompt")
	}
}

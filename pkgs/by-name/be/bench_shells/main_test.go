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

	got := prepareProbeEnv(base)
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
	for _, removed := range []string{"ZELLIJ", "HERDR_ENV", "HERDR_WORKSPACE_ID"} {
		if _, ok := envMap[removed]; ok {
			t.Errorf("%s should be removed", removed)
		}
	}
}

func TestPrepareProbeEnvPreservesRealTermAndHighShlvl(t *testing.T) {
	got := prepareProbeEnv([]string{"TERM=xterm-ghostty", "SHLVL=4"})
	if !slices.Contains(got, "TERM=xterm-ghostty") {
		t.Errorf("TERM was overwritten: %v", got)
	}
	if !slices.Contains(got, "SHLVL=4") {
		t.Errorf("SHLVL was overwritten: %v", got)
	}
}

func TestBuildHyperfineArgsRespectsUserOverrides(t *testing.T) {
	cases := []benchCase{{name: "bash", cmd: []string{"bash", "--norc", "-i"}}}

	gotDefault := buildHyperfineArgs("/bin/bench_shells", nil, cases)
	wantDefault := []string{
		"--warmup", "3",
		"--runs", "10",
		"--shell", "none",
		"--command-name", "bash",
		"'/bin/bench_shells' --probe -- 'bash' '--norc' '-i'",
	}
	if !slices.Equal(gotDefault, wantDefault) {
		t.Fatalf("default args mismatch:\ngot:  %v\nwant: %v", gotDefault, wantDefault)
	}

	gotOverride := buildHyperfineArgs("/bin/bench_shells", []string{"--runs", "5", "--warmup=1", "--style", "basic"}, cases)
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

	if err := probeShell([]string{"bash", "--norc", "--noprofile", "-i"}, 5*time.Second); err != nil {
		t.Fatalf("probeShell(bash) failed: %v", err)
	}

	if err := probeShell([]string{"bash", "--norc", "--noprofile", "-c", "exit 1"}, 5*time.Second); err == nil {
		t.Fatal("probeShell should fail when shell exits before printing a prompt")
	}
}

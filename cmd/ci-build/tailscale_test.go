package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeTailscaleRunner struct {
	bins         tailscaleBins
	resolveErr   error
	startErr     error
	pid          int
	waited       bool
	hostname     string
	token        string
	tokenErr     error
	statusSeq    [][]byte
	statusErrSeq []error
	statusCalls  int
	runErrSeq    []error
	runCalls     [][]string
	lookupErrSeq []error
	lookupCalls  []string
	sleeps       []time.Duration
}

func (f *fakeTailscaleRunner) ResolveBins(context.Context) (tailscaleBins, error) {
	return f.bins, f.resolveErr
}

func (f *fakeTailscaleRunner) StartDaemon(context.Context, string) (int, func(), error) {
	if f.startErr != nil {
		return 0, nil, f.startErr
	}
	return f.pid, func() { f.waited = true }, nil
}

func (f *fakeTailscaleRunner) Output(_ context.Context, _ string, _ ...string) ([]byte, error) {
	idx := f.statusCalls
	f.statusCalls++
	var err error
	if idx < len(f.statusErrSeq) {
		err = f.statusErrSeq[idx]
	}
	var out []byte
	if idx < len(f.statusSeq) {
		out = f.statusSeq[idx]
	}
	return out, err
}

func (f *fakeTailscaleRunner) Run(_ context.Context, name string, args ...string) error {
	call := append([]string{name}, args...)
	f.runCalls = append(f.runCalls, call)
	idx := len(f.runCalls) - 1
	if idx < len(f.runErrSeq) {
		return f.runErrSeq[idx]
	}
	return nil
}

func (f *fakeTailscaleRunner) GetOIDCToken(string) (string, error) {
	return f.token, f.tokenErr
}

func (f *fakeTailscaleRunner) Hostname() (string, error) {
	return f.hostname, nil
}

func (f *fakeTailscaleRunner) LookupHost(_ context.Context, host string) ([]string, error) {
	idx := len(f.lookupCalls)
	f.lookupCalls = append(f.lookupCalls, host)
	if idx < len(f.lookupErrSeq) && f.lookupErrSeq[idx] != nil {
		return nil, f.lookupErrSeq[idx]
	}
	return []string{"100.64.0.10"}, nil
}

func (f *fakeTailscaleRunner) Sleep(d time.Duration) {
	f.sleeps = append(f.sleeps, d)
}

func TestTailscaleOIDCConfigFromEnv(t *testing.T) {
	t.Run("disabled when all env vars are unset", func(t *testing.T) {
		t.Setenv("TAILSCALE_OAUTH_CLIENT_ID", "")
		t.Setenv("TAILSCALE_AUDIENCE", "")
		t.Setenv("TAILSCALE_TAGS", "")

		_, enabled, err := tailscaleOIDCConfigFromEnv()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if enabled {
			t.Fatal("expected disabled when env vars are empty")
		}
	})

	t.Run("fails closed when partially configured", func(t *testing.T) {
		t.Setenv("TAILSCALE_OAUTH_CLIENT_ID", "cid")
		t.Setenv("TAILSCALE_AUDIENCE", "")
		t.Setenv("TAILSCALE_TAGS", "tag:ci")

		_, _, err := tailscaleOIDCConfigFromEnv()
		if err == nil {
			t.Fatal("expected error for partial config")
		}
	})

	t.Run("rejects newline characters", func(t *testing.T) {
		t.Setenv("TAILSCALE_OAUTH_CLIENT_ID", "cid\nbad")
		t.Setenv("TAILSCALE_AUDIENCE", "aud")
		t.Setenv("TAILSCALE_TAGS", "tag:ci")

		_, _, err := tailscaleOIDCConfigFromEnv()
		if err == nil {
			t.Fatal("expected error for newline in env var")
		}
	})
}

func TestFormatTailscaleHostname(t *testing.T) {
	long := strings.Repeat("a", 80)
	got := formatTailscaleHostname(long)
	if len(got) != 63 {
		t.Fatalf("len(formatTailscaleHostname) = %d, want 63", len(got))
	}
	if !strings.HasPrefix(got, "github-") {
		t.Fatalf("got %q, want github- prefix", got)
	}

	trailingDash := strings.Repeat("a", 55) + "-extra"
	if got := formatTailscaleHostname(trailingDash); strings.HasSuffix(got, "-") {
		t.Fatalf("hostname should not end with dash: %q", got)
	}
}

func TestConnectTailscaleLifecycle(t *testing.T) {
	t.Run("polls daemon, retries up, verifies Running, waits for DNS, and cleans up", func(t *testing.T) {
		t.Setenv("NIKS3_SERVER_URL", "http://vps:8080")
		r := &fakeTailscaleRunner{
			bins:     tailscaleBins{Tailscale: "/nix/store/ts/bin/tailscale", Tailscaled: "/nix/store/ts/bin/tailscaled"},
			pid:      4242,
			hostname: "runner-1",
			token:    "secret-oidc-jwt",
			statusErrSeq: []error{
				errors.New("daemon starting"),
				nil,
				nil,
			},
			statusSeq: [][]byte{
				nil,
				[]byte(`{"BackendState":"NeedsLogin"}`),
				[]byte(`{"BackendState":"Running"}`),
			},
			runErrSeq: []error{
				errors.New("temporary control error"),
				nil,
			},
			lookupErrSeq: []error{
				errors.New("dial tcp: lookup vps on 127.0.0.53:53: server misbehaving"),
				nil,
			},
		}

		cleanup, err := connectTailscale(context.Background(), tailscaleOIDCConfig{
			ClientID: "cid-123",
			Audience: "https://tailscale.example",
			Tags:     "tag:ci",
		}, r)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !slices.Equal(r.lookupCalls, []string{"vps", "vps"}) {
			t.Fatalf("lookup calls = %v, want [vps vps]", r.lookupCalls)
		}

		wantUp := []string{
			"sudo",
			"/nix/store/ts/bin/tailscale",
			"up",
			"--advertise-tags=tag:ci",
			"--hostname=github-runner-1",
			"--accept-routes",
			"--client-id=cid-123?preauthorized=true&ephemeral=true",
			"--id-token=secret-oidc-jwt",
		}
		if len(r.runCalls) != 2 {
			t.Fatalf("got %d run calls before cleanup, want 2", len(r.runCalls))
		}
		if !slices.Equal(r.runCalls[1], wantUp) {
			t.Fatalf("up call = %v, want %v", r.runCalls[1], wantUp)
		}

		cleanup()
		if !r.waited {
			t.Fatal("expected cleanup to wait for daemon exit")
		}
		wantCleanup := [][]string{
			{"sudo", "/nix/store/ts/bin/tailscale", "logout"},
			{"sudo", "pkill", "-P", "4242"},
			{"sudo", "/nix/store/ts/bin/tailscaled", "--cleanup"},
		}
		gotCleanup := r.runCalls[2:]
		if len(gotCleanup) != len(wantCleanup) {
			t.Fatalf("cleanup calls = %v, want %v", gotCleanup, wantCleanup)
		}
		for i := range wantCleanup {
			if !slices.Equal(gotCleanup[i], wantCleanup[i]) {
				t.Fatalf("cleanup call %d = %v, want %v", i, gotCleanup[i], wantCleanup[i])
			}
		}
	})

	t.Run("cleans up daemon when backend state is not Running", func(t *testing.T) {
		r := &fakeTailscaleRunner{
			bins:     tailscaleBins{Tailscale: "/nix/store/ts/bin/tailscale", Tailscaled: "/nix/store/ts/bin/tailscaled"},
			pid:      999,
			hostname: "runner-2",
			token:    "secret-oidc-jwt",
			statusSeq: [][]byte{
				[]byte(`{"BackendState":"NeedsLogin"}`),
				[]byte(`{"BackendState":"Stopped"}`),
			},
		}

		_, err := connectTailscale(context.Background(), tailscaleOIDCConfig{
			ClientID: "cid-123",
			Audience: "https://tailscale.example",
			Tags:     "tag:ci",
		}, r)
		if err == nil {
			t.Fatal("expected error when backend state is Stopped")
		}
		if !r.waited {
			t.Fatal("expected daemon cleanup on failure")
		}
	})

	t.Run("cleans up daemon when NIKS3 host never resolves", func(t *testing.T) {
		t.Setenv("NIKS3_SERVER_URL", "http://vps:8080")
		lookupErrs := make([]error, 30)
		for i := range lookupErrs {
			lookupErrs[i] = errors.New("server misbehaving")
		}
		r := &fakeTailscaleRunner{
			bins:     tailscaleBins{Tailscale: "/nix/store/ts/bin/tailscale", Tailscaled: "/nix/store/ts/bin/tailscaled"},
			pid:      1001,
			hostname: "runner-3",
			token:    "secret-oidc-jwt",
			statusSeq: [][]byte{
				[]byte(`{"BackendState":"NeedsLogin"}`),
				[]byte(`{"BackendState":"Running"}`),
			},
			lookupErrSeq: lookupErrs,
		}

		_, err := connectTailscale(context.Background(), tailscaleOIDCConfig{
			ClientID: "cid-123",
			Audience: "https://tailscale.example",
			Tags:     "tag:ci",
		}, r)
		if err == nil {
			t.Fatal("expected error when DNS lookup keeps failing")
		}
		if len(r.lookupCalls) != 30 {
			t.Fatalf("got %d lookup calls, want 30", len(r.lookupCalls))
		}
		if !r.waited {
			t.Fatal("expected daemon cleanup on DNS failure")
		}
	})
}

func TestHostnameToVerifyFromURL(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"http://vps:8080", "vps"},
		{"https://cache.example.ts.net/path", "cache.example.ts.net"},
		{"http://100.64.0.10:8080", ""},
		{"http://[fd7a:115c:a1e0::1]:8080", ""},
	}
	for _, tc := range cases {
		if got := hostnameToVerifyFromURL(tc.raw); got != tc.want {
			t.Errorf("hostnameToVerifyFromURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

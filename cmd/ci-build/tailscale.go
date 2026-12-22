package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type tailscaleOIDCConfig struct {
	ClientID string
	Audience string
	Tags     string
}

type tailscaleStatus struct {
	BackendState string `json:"BackendState"`
}

type tailscaleBins struct {
	Tailscale  string
	Tailscaled string
}

type tailscaleRunner interface {
	ResolveBins(ctx context.Context) (tailscaleBins, error)
	StartDaemon(ctx context.Context, tailscaledBin string) (pid int, wait func(), err error)
	Output(ctx context.Context, name string, args ...string) ([]byte, error)
	Run(ctx context.Context, name string, args ...string) error
	GetOIDCToken(audience string) (string, error)
	Hostname() (string, error)
	LookupHost(ctx context.Context, host string) ([]string, error)
	Sleep(d time.Duration)
}

type realTailscaleRunner struct{}

func (realTailscaleRunner) ResolveBins(ctx context.Context) (tailscaleBins, error) {
	repoRoot, err := gitRepoRoot()
	if err != nil {
		return tailscaleBins{}, err
	}
	// Resolve tailscale from the flake-pinned nixpkgs input so CI tracks
	// flake.lock updates instead of an unpinned upstream tarball or stale action default.
	out, err := exec.CommandContext(
		ctx,
		"nix", "build", "--no-link", "--print-out-paths",
		"--inputs-from", repoRoot,
		"nixpkgs#tailscale",
	).Output()
	if err != nil {
		return tailscaleBins{}, fmt.Errorf("building nixpkgs#tailscale: %w", err)
	}
	storePath := strings.TrimSpace(strings.Split(strings.TrimSpace(string(out)), "\n")[0])
	if storePath == "" {
		return tailscaleBins{}, errors.New("nix build nixpkgs#tailscale returned empty path")
	}
	return tailscaleBins{
		Tailscale:  filepath.Join(storePath, "bin", "tailscale"),
		Tailscaled: filepath.Join(storePath, "bin", "tailscaled"),
	}, nil
}

func (realTailscaleRunner) StartDaemon(_ context.Context, tailscaledBin string) (int, func(), error) {
	logFile, err := os.CreateTemp("", "tailscaled-*.log")
	if err != nil {
		return 0, nil, fmt.Errorf("creating tailscaled log file: %w", err)
	}
	cmd := exec.Command("sudo", tailscaledBin, "--state=mem:")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		os.Remove(logFile.Name())
		return 0, nil, fmt.Errorf("starting tailscaled: %w", err)
	}
	waitDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		_ = logFile.Close()
		close(waitDone)
	}()
	wait := func() {
		select {
		case <-waitDone:
		case <-time.After(5 * time.Second):
		}
		_ = os.Remove(logFile.Name())
	}
	return cmd.Process.Pid, wait, nil
}

func (realTailscaleRunner) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

func (realTailscaleRunner) Run(ctx context.Context, name string, args ...string) error {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func (realTailscaleRunner) GetOIDCToken(audience string) (string, error) {
	reqURL := os.Getenv("ACTIONS_ID_TOKEN_REQUEST_URL")
	reqToken := os.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN")
	if reqURL == "" || reqToken == "" {
		return "", errors.New("GitHub Actions OIDC environment variables (ACTIONS_ID_TOKEN_REQUEST_URL, ACTIONS_ID_TOKEN_REQUEST_TOKEN) are not set")
	}
	return getOIDCTokenWithRetry(reqURL, reqToken, audience, 3, 2*time.Second, 30*time.Second)
}

func (realTailscaleRunner) Hostname() (string, error) {
	return os.Hostname()
}

func (realTailscaleRunner) LookupHost(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

func (realTailscaleRunner) Sleep(d time.Duration) {
	time.Sleep(d)
}

func tailscaleOIDCConfigFromEnv() (tailscaleOIDCConfig, bool, error) {
	cfg := tailscaleOIDCConfig{
		ClientID: strings.TrimSpace(os.Getenv("TAILSCALE_OAUTH_CLIENT_ID")),
		Audience: strings.TrimSpace(os.Getenv("TAILSCALE_AUDIENCE")),
		Tags:     strings.TrimSpace(os.Getenv("TAILSCALE_TAGS")),
	}
	if cfg.ClientID == "" && cfg.Audience == "" && cfg.Tags == "" {
		return tailscaleOIDCConfig{}, false, nil
	}
	if cfg.ClientID == "" || cfg.Audience == "" || cfg.Tags == "" {
		return tailscaleOIDCConfig{}, false, errors.New("TAILSCALE_OAUTH_CLIENT_ID, TAILSCALE_AUDIENCE, and TAILSCALE_TAGS must all be set together")
	}
	for _, pair := range []struct {
		name  string
		value string
	}{
		{"TAILSCALE_OAUTH_CLIENT_ID", cfg.ClientID},
		{"TAILSCALE_AUDIENCE", cfg.Audience},
		{"TAILSCALE_TAGS", cfg.Tags},
	} {
		if strings.ContainsAny(pair.value, "\r\n") {
			return tailscaleOIDCConfig{}, false, fmt.Errorf("%s contains control characters", pair.name)
		}
	}
	return cfg, true, nil
}

func formatTailscaleHostname(raw string) string {
	name := "github-" + strings.TrimSpace(raw)
	if len(name) > 63 {
		name = name[:63]
	}
	name = strings.TrimRight(name, "-")
	if name == "" {
		return "github-runner"
	}
	return name
}

func parseTailscaleStatusJSON(data []byte) (tailscaleStatus, error) {
	var status tailscaleStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return tailscaleStatus{}, err
	}
	return status, nil
}

func connectTailscaleFromEnv(ctx context.Context) (func(), error) {
	cfg, enabled, err := tailscaleOIDCConfigFromEnv()
	if err != nil {
		return nil, err
	}
	if !enabled {
		return func() {}, nil
	}
	return connectTailscale(ctx, cfg, realTailscaleRunner{})
}

func connectTailscale(ctx context.Context, cfg tailscaleOIDCConfig, r tailscaleRunner) (func(), error) {
	bins, err := r.ResolveBins(ctx)
	if err != nil {
		return nil, err
	}

	fmt.Println("Starting tailscaled daemon from nixpkgs#tailscale...")
	pid, waitDaemon, err := r.StartDaemon(ctx, bins.Tailscaled)
	if err != nil {
		return nil, err
	}

	cleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		if err := r.Run(cleanupCtx, "sudo", bins.Tailscale, "logout"); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: tailscale logout failed: %v\n", err)
		}
		// pid is the sudo parent of tailscaled; stop its child process before --cleanup.
		if err := r.Run(cleanupCtx, "sudo", "pkill", "-P", strconv.Itoa(pid)); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: stopping tailscaled failed: %v\n", err)
		}
		waitDaemon()
		if err := r.Run(cleanupCtx, "sudo", bins.Tailscaled, "--cleanup"); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: tailscaled --cleanup failed: %v\n", err)
		}
	}

	if err := waitForTailscaledReady(ctx, bins.Tailscale, r); err != nil {
		cleanup()
		return nil, err
	}

	rawHostname, err := r.Hostname()
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("getting hostname: %w", err)
	}
	hostname := formatTailscaleHostname(rawHostname)

	const maxAttempts = 5
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		idToken, err := r.GetOIDCToken(cfg.Audience)
		if err != nil {
			lastErr = fmt.Errorf("getting Tailscale OIDC token: %w", err)
		} else {
			upCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			err = r.Run(
				upCtx,
				"sudo",
				bins.Tailscale,
				"up",
				"--advertise-tags="+cfg.Tags,
				"--hostname="+hostname,
				"--accept-routes",
				"--client-id="+cfg.ClientID+"?preauthorized=true&ephemeral=true",
				"--id-token="+idToken,
			)
			cancel()
			if err == nil {
				lastErr = nil
				break
			}
			// Never include command args in error messages so the OIDC ID token cannot leak.
			lastErr = fmt.Errorf("tailscale up attempt %d failed: %w", attempt, err)
		}

		if attempt < maxAttempts {
			fmt.Fprintf(os.Stderr, "Warning: %v; retrying...\n", lastErr)
			r.Sleep(time.Duration(attempt*2) * time.Second)
		}
	}
	if lastErr != nil {
		cleanup()
		return nil, lastErr
	}

	out, err := r.Output(ctx, bins.Tailscale, "status", "--json")
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("checking tailscale status: %w", err)
	}
	status, err := parseTailscaleStatusJSON(out)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("parsing tailscale status: %w", err)
	}
	if status.BackendState != "Running" {
		cleanup()
		return nil, fmt.Errorf("tailscale backend state is %q, want Running", status.BackendState)
	}

	if host := hostnameToVerifyFromURL(os.Getenv("NIKS3_SERVER_URL")); host != "" {
		if err := waitForHostResolvable(ctx, host, r); err != nil {
			cleanup()
			return nil, err
		}
	}

	fmt.Println("Tailscale connected.")
	return cleanup, nil
}

func hostnameToVerifyFromURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if host == "" {
		return ""
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}
	return host
}

// Go's pure-Go resolver (CGO_ENABLED=0) caches /etc/resolv.conf for 5 seconds.
// Calling GetOIDCToken before `tailscale up` populates that cache without the
// tailnet MagicDNS search domain, so subsequent in-process lookups (e.g. createPin)
// fail with "server misbehaving" until the cache refreshes.
func waitForHostResolvable(ctx context.Context, host string, r tailscaleRunner) error {
	const (
		maxAttempts    = 30
		pollInterval   = 500 * time.Millisecond
		attemptTimeout = 2 * time.Second
	)
	var lastErr error
	for attempt := range maxAttempts {
		lookupCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		addrs, err := r.LookupHost(lookupCtx, host)
		cancel()
		if err == nil && len(addrs) > 0 {
			return nil
		}
		if err != nil {
			lastErr = err
		} else {
			lastErr = errors.New("DNS lookup returned no addresses")
		}
		if attempt < maxAttempts-1 {
			r.Sleep(pollInterval)
		}
	}
	return fmt.Errorf("resolving %s after Tailscale connect failed: %w", host, lastErr)
}

func waitForTailscaledReady(ctx context.Context, tailscaleBin string, r tailscaleRunner) error {
	const (
		maxAttempts  = 30
		pollInterval = 500 * time.Millisecond
	)
	var lastErr error
	for attempt := range maxAttempts {
		out, err := r.Output(ctx, tailscaleBin, "status", "--json")
		if err == nil {
			if _, parseErr := parseTailscaleStatusJSON(out); parseErr == nil {
				return nil
			} else {
				lastErr = parseErr
			}
		} else {
			lastErr = err
		}
		if attempt < maxAttempts-1 {
			r.Sleep(pollInterval)
		}
	}
	return fmt.Errorf("tailscaled did not become ready in time: %w", lastErr)
}

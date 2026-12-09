package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kachick/dotfiles/internal/dprintcfg"
)

const (
	dprintGlobalConfigPath     = "config/dprint/dprint.jsonc"
	dprintCacheHashesPath      = "pkgs/by-name/dp/dprint-global-plugin-cache/hashes.json"
	dprintCacheFlakeAttr       = ".#dprint-global-plugin-cache"
	dprintCacheOfflineTestAttr = ".#dprint-global-plugin-cache.passthru.tests.offline-format"
	syncDprintCacheCommitMsg   = "Sync dprint plugin cache hashes"
)

type syncDprintCacheEnv struct {
	botPRSyncEnv
	readFile    func(name string) ([]byte, error)
	writeFile   func(name string, data []byte, perm os.FileMode) error
	fetchSRI256 func(ctx context.Context, rawURL string) (string, error)
}

func defaultSyncDprintCacheEnv() syncDprintCacheEnv {
	return syncDprintCacheEnv{
		botPRSyncEnv: defaultBotPRSyncEnv(),
		readFile:     os.ReadFile,
		writeFile:    os.WriteFile,
		fetchSRI256:  fetchURLSRI256,
	}
}

func fetchURLSRI256(ctx context.Context, rawURL string) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("creating request for %s: %w", rawURL, err)
	}

	resp, err := newHTTPClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("fetching %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetching %s: unexpected HTTP %d", rawURL, resp.StatusCode)
	}

	h := sha256.New()
	if _, err := io.Copy(h, resp.Body); err != nil {
		return "", fmt.Errorf("reading %s: %w", rawURL, err)
	}
	return "sha256-" + base64.StdEncoding.EncodeToString(h.Sum(nil)), nil
}

func updateDprintCacheHashesLocal(e syncDprintCacheEnv) (bool, error) {
	cfgBytes, err := e.readFile(dprintGlobalConfigPath)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", dprintGlobalConfigPath, err)
	}
	cfg, err := dprintcfg.Parse(cfgBytes)
	if err != nil {
		return false, fmt.Errorf("parsing %s: %w", dprintGlobalConfigPath, err)
	}
	if len(cfg.Plugins) == 0 {
		return false, fmt.Errorf("%s: plugins must not be empty", dprintGlobalConfigPath)
	}

	existing := make(map[string]string)
	origHashesBytes, err := e.readFile(dprintCacheHashesPath)
	if err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("reading %s: %w", dprintCacheHashesPath, err)
	}
	if len(bytes.TrimSpace(origHashesBytes)) > 0 {
		if err := json.Unmarshal(origHashesBytes, &existing); err != nil {
			return false, fmt.Errorf("parsing %s: %w", dprintCacheHashesPath, err)
		}
	}

	updated := make(map[string]string, len(cfg.Plugins))
	ctx := context.Background()
	for _, spec := range cfg.Plugins {
		rawURL, err := dprintcfg.NpmTarballURL(spec)
		if err != nil {
			return false, err
		}
		if hash, ok := existing[spec]; ok && strings.HasPrefix(hash, "sha256-") {
			updated[spec] = hash
			continue
		}
		fmt.Fprintf(e.stdout, "Fetching hash for %s...\n", spec)
		hash, err := e.fetchSRI256(ctx, rawURL)
		if err != nil {
			return false, err
		}
		updated[spec] = hash
	}

	formatted, err := json.Marshal(updated, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return false, fmt.Errorf("formatting %s: %w", dprintCacheHashesPath, err)
	}
	formatted = append(formatted, '\n')
	if bytes.Equal(origHashesBytes, formatted) {
		return false, nil
	}

	if err := e.writeFile(dprintCacheHashesPath, formatted, 0o644); err != nil {
		return false, fmt.Errorf("writing %s: %w", dprintCacheHashesPath, err)
	}

	if err := e.runCmd(
		"nix",
		"build",
		"--no-link",
		"--no-update-lock-file",
		dprintCacheFlakeAttr,
		dprintCacheOfflineTestAttr,
	); err != nil {
		return false, fmt.Errorf("verifying updated %s: %w", dprintCacheFlakeAttr, err)
	}

	return true, nil
}

func runSyncDprintCache(args []string) error {
	fs := flag.NewFlagSet("sync-dprint-cache", flag.ContinueOnError)
	local := fs.Bool("local", false, "Update the dprint plugin cache hashes in the current working tree without touching PRs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("sync-dprint-cache does not accept positional arguments")
	}

	e := defaultSyncDprintCacheEnv()
	if *local {
		changed, err := updateDprintCacheHashesLocal(e)
		if err != nil {
			return err
		}
		if changed {
			fmt.Fprintf(e.stdout, "Updated %s\n", dprintCacheHashesPath)
		} else {
			fmt.Fprintf(e.stdout, "%s is already up to date\n", dprintCacheHashesPath)
		}
		return nil
	}
	return syncDprintCache(e)
}

func syncDprintCache(e syncDprintCacheEnv) error {
	return syncBotPRs(e.botPRSyncEnv, botPRSyncSpec{
		label:      "global dprint",
		targetPath: dprintGlobalConfigPath,
		commitMsg:  syncDprintCacheCommitMsg,
		stagePaths: []string{dprintCacheHashesPath},
		syncBranch: func() (bool, error) {
			return updateDprintCacheHashesLocal(e)
		},
	})
}

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	defaultConfigPath = "config/firefox/langpack-ja.json"
	defaultFlakeAttr  = ".#nixosConfigurations.installer.pkgs.firefox.version"
	defaultCommitMsg  = "Sync Firefox ja langpack hash"
)

type langpackSpec struct {
	Version string `json:"version"`
	Hash    string `json:"hash"`
}

type syncEnv struct {
	stdout      io.Writer
	stderr      io.Writer
	readFile    func(name string) ([]byte, error)
	writeFile   func(name string, data []byte, perm os.FileMode) error
	evalVersion func() (string, error)
	fetchSRI256 func(ctx context.Context, rawURL string) (string, error)
	runCmd      func(name string, args ...string) error
	cmdExitOK   func(name string, args ...string) bool
}

func defaultSyncEnv() syncEnv {
	return syncEnv{
		stdout:      os.Stdout,
		stderr:      os.Stderr,
		readFile:    os.ReadFile,
		writeFile:   os.WriteFile,
		evalVersion: evalFirefoxVersion,
		fetchSRI256: fetchURLSRI256,
		runCmd: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			return cmd.Run()
		},
		cmdExitOK: func(name string, args ...string) bool {
			return exec.Command(name, args...).Run() == nil
		},
	}
}

func evalFirefoxVersion() (string, error) {
	cmd := exec.Command("nix", "eval", "--raw", "--no-update-lock-file", defaultFlakeAttr)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("evaluating %s: %w", defaultFlakeAttr, err)
	}
	ver := strings.TrimSpace(string(out))
	if ver == "" {
		return "", fmt.Errorf("%s returned empty version", defaultFlakeAttr)
	}
	return ver, nil
}

func langpackURL(version string) string {
	return fmt.Sprintf("https://releases.mozilla.org/pub/firefox/releases/%s/linux-x86_64/xpi/ja.xpi", version)
}

func fetchURLSRI256(ctx context.Context, rawURL string) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("creating request for %s: %w", rawURL, err)
	}

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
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

func syncLangpack(ctx context.Context, configPath string, doCommit bool, e syncEnv) (bool, error) {
	version, err := e.evalVersion()
	if err != nil {
		return false, err
	}

	var existing langpackSpec
	origBytes, err := e.readFile(configPath)
	if err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("reading %s: %w", configPath, err)
	}
	if len(bytes.TrimSpace(origBytes)) > 0 {
		if err := json.Unmarshal(origBytes, &existing, json.RejectUnknownMembers(true)); err != nil {
			return false, fmt.Errorf("parsing %s: %w", configPath, err)
		}
	}

	if existing.Version == version && strings.HasPrefix(existing.Hash, "sha256-") {
		fmt.Fprintf(e.stdout, "%s is already up to date (Firefox %s)\n", configPath, version)
		return false, nil
	}

	url := langpackURL(version)
	fmt.Fprintf(e.stdout, "Fetching hash for Firefox %s ja.xpi...\n", version)
	hash, err := e.fetchSRI256(ctx, url)
	if err != nil {
		return false, err
	}

	updated := langpackSpec{
		Version: version,
		Hash:    hash,
	}
	formatted, err := json.Marshal(updated, jsontext.WithIndent("  "))
	if err != nil {
		return false, fmt.Errorf("formatting %s: %w", configPath, err)
	}
	formatted = append(formatted, '\n')

	if err := e.writeFile(configPath, formatted, 0o644); err != nil {
		return false, fmt.Errorf("writing %s: %w", configPath, err)
	}
	fmt.Fprintf(e.stdout, "Updated %s to Firefox %s\n", configPath, version)

	if doCommit {
		if err := e.runCmd("git", "add", configPath); err != nil {
			return true, fmt.Errorf("staging %s: %w", configPath, err)
		}
		if !e.cmdExitOK("git", "diff-index", "--cached", "--quiet", "HEAD") {
			if err := e.runCmd("git", "commit", "--no-gpg-sign", "-m", defaultCommitMsg); err != nil {
				return true, fmt.Errorf("committing %s: %w", configPath, err)
			}
		}
	}

	return true, nil
}

func run(args []string, e syncEnv) error {
	fs := flag.NewFlagSet("sync-firefox-langpack", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	configPath := fs.String("config", defaultConfigPath, "Path to the Firefox ja langpack JSON file")
	doCommit := fs.Bool("commit", false, "Commit the updated JSON file if changed")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("sync-firefox-langpack does not accept positional arguments")
	}

	_, err := syncLangpack(context.Background(), *configPath, *doCommit, e)
	return err
}

func main() {
	if err := run(os.Args[1:], defaultSyncEnv()); err != nil {
		fmt.Fprintf(os.Stderr, "sync-firefox-langpack: %v\n", err)
		os.Exit(1)
	}
}

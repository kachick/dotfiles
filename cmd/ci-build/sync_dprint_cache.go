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
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	dprintGlobalConfigPath     = "config/dprint/dprint.jsonc"
	dprintCacheHashesPath      = "pkgs/by-name/dp/dprint-global-plugin-cache/hashes.json"
	dprintCacheFlakeAttr       = ".#dprint-global-plugin-cache"
	dprintCacheOfflineTestAttr = ".#dprint-global-plugin-cache.passthru.tests.offline-format"
	syncDprintCacheCommitMsg   = "Sync dprint plugin cache hashes"
)

var pinnedNpmPluginRe = regexp.MustCompile(`^npm:(@[^/@\s]+/)?[^/@\s]+@[^/@\s]+$`)

type syncDprintCacheEnv struct {
	stdout      io.Writer
	cmdOutput   func(name string, args ...string) ([]byte, error)
	runCmd      func(name string, args ...string) error
	cmdExitOK   func(name string, args ...string) bool
	readFile    func(name string) ([]byte, error)
	writeFile   func(name string, data []byte, perm os.FileMode) error
	fetchSRI256 func(ctx context.Context, rawURL string) (string, error)
}

func defaultSyncDprintCacheEnv() syncDprintCacheEnv {
	return syncDprintCacheEnv{
		stdout: os.Stdout,
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			cmd := exec.Command(name, args...)
			cmd.Stderr = os.Stderr
			return cmd.Output()
		},
		runCmd: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			return cmd.Run()
		},
		cmdExitOK: func(name string, args ...string) bool {
			return exec.Command(name, args...).Run() == nil
		},
		readFile:    os.ReadFile,
		writeFile:   os.WriteFile,
		fetchSRI256: fetchURLSRI256,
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

func npmPluginTarballURL(spec string) (string, error) {
	if !pinnedNpmPluginRe.MatchString(spec) {
		return "", fmt.Errorf("unsupported non-npm or unpinned dprint plugin %q", spec)
	}
	withoutPrefix := strings.TrimPrefix(spec, "npm:")
	idx := strings.LastIndex(withoutPrefix, "@")
	pkgName := withoutPrefix[:idx]
	version := withoutPrefix[idx+1:]
	unscopedName := pkgName
	if slash := strings.LastIndex(pkgName, "/"); slash >= 0 {
		unscopedName = pkgName[slash+1:]
	}
	return fmt.Sprintf("https://registry.npmjs.org/%s/-/%s-%s.tgz", pkgName, unscopedName, version), nil
}

func stripJSONCComments(src []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(src))

	inString := false
	escaped := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inString {
			out.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}

		if c == '"' {
			inString = true
			out.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}
				if i < len(src) {
					out.WriteByte('\n')
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				i++
				continue
			}
		}
		out.WriteByte(c)
	}
	return out.Bytes()
}

func parseGlobalDprintPlugins(data []byte) ([]string, error) {
	var cfg struct {
		Plugins []string `json:"plugins"`
	}
	if err := json.Unmarshal(stripJSONCComments(data), &cfg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", dprintGlobalConfigPath, err)
	}
	if len(cfg.Plugins) == 0 {
		return nil, fmt.Errorf("%s: plugins must not be empty", dprintGlobalConfigPath)
	}
	return cfg.Plugins, nil
}

func formatHashesJSON(hashes map[string]string) ([]byte, error) {
	keys := make([]string, 0, len(hashes))
	for k := range hashes {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var buf bytes.Buffer
	enc := jsontext.NewEncoder(&buf, jsontext.WithIndent("  "))
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return nil, err
	}
	for _, k := range keys {
		if err := enc.WriteToken(jsontext.String(k)); err != nil {
			return nil, err
		}
		if err := enc.WriteToken(jsontext.String(hashes[k])); err != nil {
			return nil, err
		}
	}
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func filterBotDprintPRBranches(prListJSON []byte) ([]string, error) {
	var prs []struct {
		HeadRefName string `json:"headRefName"`
		Author      struct {
			Login string `json:"login"`
		} `json:"author"`
		Files []struct {
			Path string `json:"path"`
		} `json:"files"`
	}
	if err := json.Unmarshal(prListJSON, &prs); err != nil {
		return nil, fmt.Errorf("parsing gh pr list JSON: %w", err)
	}

	var branches []string
	for _, pr := range prs {
		if pr.Author.Login != "app/dependabot" && pr.Author.Login != "app/renovate" {
			continue
		}
		touchesGlobalDprint := false
		for _, f := range pr.Files {
			if f.Path == dprintGlobalConfigPath {
				touchesGlobalDprint = true
				break
			}
		}
		if touchesGlobalDprint && pr.HeadRefName != "" {
			branches = append(branches, pr.HeadRefName)
		}
	}
	return branches, nil
}

func updateDprintCacheHashesLocal(e syncDprintCacheEnv) (bool, error) {
	cfgBytes, err := e.readFile(dprintGlobalConfigPath)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", dprintGlobalConfigPath, err)
	}
	plugins, err := parseGlobalDprintPlugins(cfgBytes)
	if err != nil {
		return false, err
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

	updated := make(map[string]string, len(plugins))
	ctx := context.Background()
	for _, spec := range plugins {
		rawURL, err := npmPluginTarballURL(spec)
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

	formatted, err := formatHashesJSON(updated)
	if err != nil {
		return false, fmt.Errorf("formatting %s: %w", dprintCacheHashesPath, err)
	}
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
	prJSON, err := e.cmdOutput("gh", "pr", "list", "--state", "open", "--json", "headRefName,author,files")
	if err != nil {
		return fmt.Errorf("listing open PRs: %w", err)
	}
	branches, err := filterBotDprintPRBranches(prJSON)
	if err != nil {
		return err
	}
	if len(branches) == 0 {
		fmt.Fprintln(e.stdout, "No open bot global dprint PRs found")
		return nil
	}

	for _, branch := range branches {
		fmt.Fprintf(e.stdout, "Checking %s...\n", branch)
		if err := e.runCmd("git", "fetch", "origin", branch); err != nil {
			return err
		}
		if err := e.runCmd("git", "switch", "--force-create", branch, "origin/"+branch); err != nil {
			return err
		}
		if err := e.runCmd("git", "reset", "--hard", "HEAD"); err != nil {
			return err
		}
		if err := e.runCmd("git", "clean", "--force", "-d"); err != nil {
			return err
		}

		subjectBytes, err := e.cmdOutput("git", "log", "--max-count=1", "--format=%s")
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(subjectBytes)) == syncDprintCacheCommitMsg {
			fmt.Fprintf(e.stdout, "Branch %s is already synced\n", branch)
			continue
		}

		changed, err := updateDprintCacheHashesLocal(e)
		if err != nil {
			return err
		}
		if changed && !e.cmdExitOK("git", "diff", "--exit-code", dprintCacheHashesPath) {
			fmt.Fprintf(e.stdout, "Pushing updated %s for %s...\n", dprintCacheHashesPath, branch)
			if err := e.runCmd("git", "add", dprintCacheHashesPath); err != nil {
				return err
			}
			if err := e.runCmd("git", "commit", "--message", syncDprintCacheCommitMsg); err != nil {
				return err
			}
			if err := e.runCmd("git", "push", "origin", branch); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(e.stdout, "No dprint plugin cache hash changes needed for %s\n", branch)
		}
	}
	return nil
}

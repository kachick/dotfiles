package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Overridden at Nix build time with -ldflags.
var (
	defaultTarget        = ""
	ietsBin              = "iets"
	skopeoBin            = "skopeo"
	nixPrefetchDockerBin = "nix-prefetch-docker"
)

type updaterEnv struct {
	stdout         io.Writer
	stderr         io.Writer
	httpClient     *http.Client
	getenv         func(string) string
	prefetch       func(ctx context.Context, rawURL string) (string, error)
	skopeoDigest   func(ctx context.Context, imageRef string) (string, error)
	prefetchDocker func(ctx context.Context, imageName, digest, finalName, finalTag string) ([]byte, error)

	antigravityCLIBaseURL  string
	antigravityHubManifest string
	antigravityHubDownload string
	cloudflareDocsTreesURL string
	cloudflareDownloadBase string
	antigravityCLIPackage  string
	antigravityHubPackage  string
	cloudflareWarpPackage  string
	containerBaseJSON      string
}

func defaultUpdaterEnv() updaterEnv {
	return updaterEnv{
		stdout:         os.Stdout,
		stderr:         os.Stderr,
		httpClient:     &http.Client{Timeout: 60 * time.Second},
		getenv:         os.Getenv,
		prefetch:       ietsPrefetchSHA256,
		skopeoDigest:   inspectDockerDigest,
		prefetchDocker: runNixPrefetchDocker,

		antigravityCLIBaseURL:  "https://storage.googleapis.com/antigravity-public/antigravity-cli",
		antigravityHubManifest: "https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest",
		antigravityHubDownload: "https://storage.googleapis.com/antigravity-public/antigravity-hub",
		cloudflareDocsTreesURL: "https://api.github.com/repos/cloudflare/cloudflare-docs/git/trees/production?recursive=true",
		cloudflareDownloadBase: "https://downloads.cloudflareclient.com/v1/download/noble-intel/version",
		antigravityCLIPackage:  "pkgs/by-name/an/antigravity-cli/package.nix",
		antigravityHubPackage:  "pkgs/by-name/an/antigravity-hub/package.nix",
		cloudflareWarpPackage:  "pkgs/by-name/cl/cloudflare-warp/package.nix",
		containerBaseJSON:      "containers/base-image.json",
	}
}

func ietsPrefetchSHA256(ctx context.Context, rawURL string) (string, error) {
	// Use `iets prefetch` instead of `nix store prefetch-file` so downloaded
	// artifacts for other platforms do not stay behind in `/nix/store`.
	cmd := exec.CommandContext(ctx, ietsBin, "prefetch", "--json", "--hash-type", "sha256", rawURL)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("prefetching %s: %w", rawURL, err)
	}
	var res struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return "", fmt.Errorf("parsing iets prefetch output for %s: %w", rawURL, err)
	}
	if res.Hash == "" {
		return "", fmt.Errorf("iets prefetch returned empty hash for %s", rawURL)
	}
	return res.Hash, nil
}

func httpGetBytes(ctx context.Context, client *http.Client, rawURL string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("GET %s returned %d: %s", rawURL, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return io.ReadAll(resp.Body)
}

var (
	nixVersionRe = regexp.MustCompile(`version = "([^"]*)";`)
	nixBuildIDRe = regexp.MustCompile(`buildId = "([^"]*)";`)
	nixHashRe    = regexp.MustCompile(`hash = "[^"]*";`)
)

func extractNixStringAttr(content string, re *regexp.Regexp, name string) (string, error) {
	m := re.FindStringSubmatch(content)
	if len(m) < 2 {
		return "", fmt.Errorf("attribute %q not found", name)
	}
	return m[1], nil
}

func replacePlatformHash(content, platform, newHash string) (string, error) {
	pattern := fmt.Sprintf(`(?s)(%s = fetchurl \{.*?hash = ")[^"]*(";.*?\};)`, regexp.QuoteMeta(platform))
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", err
	}
	if !re.MatchString(content) {
		return "", fmt.Errorf("platform block %q with hash not found", platform)
	}
	return re.ReplaceAllString(content, "${1}"+newHash+"${2}"), nil
}

func parseBuildIDFromURL(rawURL string) (string, error) {
	// URL format: https://storage.googleapis.com/antigravity-public/<app>/<version>-<buildId>/...
	parts := strings.Split(rawURL, "/")
	if len(parts) < 6 {
		return "", fmt.Errorf("unexpected download URL format: %s", rawURL)
	}
	whole := parts[5]
	_, buildID, ok := strings.Cut(whole, "-")
	if !ok || buildID == "" {
		return "", fmt.Errorf("missing buildId in version segment %q", whole)
	}
	return buildID, nil
}

func updateAntigravityCLI(ctx context.Context, targetVersion string, e updaterEnv) error {
	if targetVersion == "" {
		body, err := httpGetBytes(ctx, e.httpClient, e.antigravityCLIBaseURL+"/latest", nil)
		if err != nil {
			return err
		}
		targetVersion = strings.TrimSpace(string(body))
	}

	raw, err := os.ReadFile(e.antigravityCLIPackage)
	if err != nil {
		return err
	}
	content := string(raw)

	currentVersion, err := extractNixStringAttr(content, nixVersionRe, "version")
	if err != nil {
		return err
	}
	if currentVersion == targetVersion {
		fmt.Fprintf(e.stdout, "antigravity-cli is already at: %s\n", currentVersion)
		return nil
	}

	fmt.Fprintf(e.stdout, "Updating antigravity-cli: %s -> %s\n", currentVersion, targetVersion)

	manifestData, err := httpGetBytes(ctx, e.httpClient, e.antigravityCLIBaseURL+"/"+targetVersion+"/manifest.json", nil)
	if err != nil {
		return err
	}
	var manifest struct {
		Platforms struct {
			LinuxX64 struct {
				URL string `json:"url"`
			} `json:"linux-x64"`
			LinuxARM struct {
				URL string `json:"url"`
			} `json:"linux-arm"`
			DarwinARM struct {
				URL string `json:"url"`
			} `json:"darwin-arm"`
		} `json:"platforms"`
	}
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		return fmt.Errorf("parsing manifest.json: %w", err)
	}

	latestBuildID, err := parseBuildIDFromURL(manifest.Platforms.LinuxX64.URL)
	if err != nil {
		return err
	}
	currentBuildID, err := extractNixStringAttr(content, nixBuildIDRe, "buildId")
	if err != nil {
		return err
	}

	linuxX64Hash, err := e.prefetch(ctx, manifest.Platforms.LinuxX64.URL)
	if err != nil {
		return err
	}
	linuxARMHash, err := e.prefetch(ctx, manifest.Platforms.LinuxARM.URL)
	if err != nil {
		return err
	}
	darwinARMHash, err := e.prefetch(ctx, manifest.Platforms.DarwinARM.URL)
	if err != nil {
		return err
	}

	updated := strings.Replace(content, fmt.Sprintf(`version = %q;`, currentVersion), fmt.Sprintf(`version = %q;`, targetVersion), 1)
	updated = strings.Replace(updated, fmt.Sprintf(`buildId = %q;`, currentBuildID), fmt.Sprintf(`buildId = %q;`, latestBuildID), 1)
	for _, entry := range []struct {
		platform string
		hash     string
	}{
		{"x86_64-linux", linuxX64Hash},
		{"aarch64-linux", linuxARMHash},
		{"aarch64-darwin", darwinARMHash},
	} {
		updated, err = replacePlatformHash(updated, entry.platform, entry.hash)
		if err != nil {
			return err
		}
	}

	if err := os.WriteFile(e.antigravityCLIPackage, []byte(updated), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "antigravity-cli updated to %s (%s-%s)\n", targetVersion, targetVersion, latestBuildID)
	return nil
}

func parseHubManifestYAML(data []byte) (version string, buildID string, err error) {
	inFiles := false
	var firstURL string
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			inFiles = false
			if val, ok := strings.CutPrefix(trimmed, "version:"); ok {
				version = trimYAMLQuotes(val)
				continue
			}
			if trimmed == "files:" {
				inFiles = true
			}
			continue
		}
		if inFiles && firstURL == "" {
			if val, ok := strings.CutPrefix(trimmed, "- url:"); ok {
				firstURL = trimYAMLQuotes(val)
			} else if val, ok := strings.CutPrefix(trimmed, "url:"); ok {
				firstURL = trimYAMLQuotes(val)
			}
		}
	}
	if version == "" {
		return "", "", errors.New("manifest missing version field")
	}
	if firstURL == "" {
		return "", "", errors.New("manifest missing files[0].url field")
	}
	buildID, err = parseBuildIDFromURL(firstURL)
	if err != nil {
		return "", "", err
	}
	return version, buildID, nil
}

func trimYAMLQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func updateAntigravityHub(ctx context.Context, explicitVersion string, e updaterEnv) error {
	linuxData, err := httpGetBytes(ctx, e.httpClient, e.antigravityHubManifest+"/latest-x64-linux.yml", nil)
	if err != nil {
		return err
	}
	linuxVersion, targetBuildID, err := parseHubManifestYAML(linuxData)
	if err != nil {
		return fmt.Errorf("parsing linux manifest: %w", err)
	}

	targetVersion := linuxVersion
	if explicitVersion != "" {
		targetVersion = explicitVersion
	} else {
		macData, err := httpGetBytes(ctx, e.httpClient, e.antigravityHubManifest+"/latest-arm64-mac.yml", nil)
		if err != nil {
			return err
		}
		macVersion, macBuildID, err := parseHubManifestYAML(macData)
		if err != nil {
			return fmt.Errorf("parsing macOS manifest: %w", err)
		}
		if macVersion+"-"+macBuildID != targetVersion+"-"+targetBuildID {
			return fmt.Errorf("Linux (%s-%s) and macOS (%s-%s) releases differ, not updating", targetVersion, targetBuildID, macVersion, macBuildID)
		}
	}

	raw, err := os.ReadFile(e.antigravityHubPackage)
	if err != nil {
		return err
	}
	content := string(raw)

	currentVersion, err := extractNixStringAttr(content, nixVersionRe, "version")
	if err != nil {
		return err
	}
	currentBuildID, err := extractNixStringAttr(content, nixBuildIDRe, "buildId")
	if err != nil {
		return err
	}
	if currentVersion == targetVersion && currentBuildID == targetBuildID {
		fmt.Fprintf(e.stdout, "antigravity-hub is already at: %s (%s)\n", currentVersion, currentBuildID)
		return nil
	}

	wholeVersion := targetVersion + "-" + targetBuildID
	fmt.Fprintf(e.stdout, "Updating antigravity-hub: %s -> %s (%s)\n", currentVersion, targetVersion, wholeVersion)

	linuxX64Hash, err := e.prefetch(ctx, e.antigravityHubDownload+"/"+wholeVersion+"/linux-x64/Antigravity.tar.gz")
	if err != nil {
		return err
	}
	linuxARMHash, err := e.prefetch(ctx, e.antigravityHubDownload+"/"+wholeVersion+"/linux-arm/Antigravity.tar.gz")
	if err != nil {
		return err
	}
	darwinARMHash, err := e.prefetch(ctx, e.antigravityHubDownload+"/"+wholeVersion+"/darwin-arm/Antigravity.zip")
	if err != nil {
		return err
	}

	updated := strings.Replace(content, fmt.Sprintf(`version = %q;`, currentVersion), fmt.Sprintf(`version = %q;`, targetVersion), 1)
	updated = strings.Replace(updated, fmt.Sprintf(`buildId = %q;`, currentBuildID), fmt.Sprintf(`buildId = %q;`, targetBuildID), 1)
	for _, entry := range []struct {
		platform string
		hash     string
	}{
		{"x86_64-linux", linuxX64Hash},
		{"aarch64-linux", linuxARMHash},
		{"aarch64-darwin", darwinARMHash},
	} {
		updated, err = replacePlatformHash(updated, entry.platform, entry.hash)
		if err != nil {
			return err
		}
	}

	if err := os.WriteFile(e.antigravityHubPackage, []byte(updated), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "antigravity-hub updated to %s (%s)\n", targetVersion, wholeVersion)
	return nil
}

func compareDotVersions(a, b string) int {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	limit := max(len(aParts), len(bParts))
	for i := range limit {
		var ai, bi int
		if i < len(aParts) {
			ai, _ = strconv.Atoi(aParts[i])
		}
		if i < len(bParts) {
			bi, _ = strconv.Atoi(bParts[i])
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

func latestCloudflareWarpVersion(treeJSON []byte) (string, error) {
	var payload struct {
		Tree []struct {
			Path string `json:"path"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(treeJSON, &payload); err != nil {
		return "", fmt.Errorf("parsing GitHub tree JSON: %w", err)
	}

	const prefix = "src/content/warp-releases/linux/ga/"
	best := ""
	for _, entry := range payload.Tree {
		if !strings.HasPrefix(entry.Path, prefix) || !strings.HasSuffix(entry.Path, ".yaml") {
			continue
		}
		base := path.Base(entry.Path)
		ver := strings.TrimSuffix(base, ".yaml")
		if best == "" || compareDotVersions(ver, best) > 0 {
			best = ver
		}
	}
	if best == "" {
		return "", errors.New("no cloudflare-warp GA Linux release found in tree")
	}
	return best, nil
}

func updateCloudflareWarp(ctx context.Context, targetVersion string, e updaterEnv) error {
	if targetVersion == "" {
		headers := map[string]string{
			"Accept":               "application/vnd.github+json",
			"X-GitHub-Api-Version": "2022-11-28",
		}
		if token := e.getenv("GITHUB_TOKEN"); token != "" {
			headers["Authorization"] = "Bearer " + token
		}
		treeJSON, err := httpGetBytes(ctx, e.httpClient, e.cloudflareDocsTreesURL, headers)
		if err != nil {
			return err
		}
		targetVersion, err = latestCloudflareWarpVersion(treeJSON)
		if err != nil {
			return err
		}
	}

	raw, err := os.ReadFile(e.cloudflareWarpPackage)
	if err != nil {
		return err
	}
	content := string(raw)

	currentVersion, err := extractNixStringAttr(content, nixVersionRe, "version")
	if err != nil {
		return err
	}
	if currentVersion == targetVersion {
		fmt.Fprintf(e.stdout, "cloudflare-warp is already at: %s\n", currentVersion)
		return nil
	}

	fmt.Fprintf(e.stdout, "Updating cloudflare-warp: %s -> %s\n", currentVersion, targetVersion)

	hash, err := e.prefetch(ctx, e.cloudflareDownloadBase+"/"+targetVersion)
	if err != nil {
		return err
	}

	updated := strings.Replace(content, fmt.Sprintf(`version = %q;`, currentVersion), fmt.Sprintf(`version = %q;`, targetVersion), 1)
	if !nixHashRe.MatchString(updated) {
		return errors.New("hash attribute not found in cloudflare-warp package.nix")
	}
	updated = nixHashRe.ReplaceAllString(updated, fmt.Sprintf(`hash = %q;`, hash))

	if err := os.WriteFile(e.cloudflareWarpPackage, []byte(updated), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "cloudflare-warp updated to %s\n", targetVersion)
	return nil
}

func inspectDockerDigest(ctx context.Context, imageRef string) (string, error) {
	cmd := exec.CommandContext(ctx, skopeoBin, "--override-os", "linux", "--override-arch", "amd64", "--insecure-policy", "inspect", imageRef)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("running skopeo inspect on %s: %w", imageRef, err)
	}
	var res struct {
		Digest string `json:"Digest"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return "", fmt.Errorf("parsing skopeo output: %w", err)
	}
	if res.Digest == "" {
		return "", fmt.Errorf("skopeo returned empty Digest for %s", imageRef)
	}
	return res.Digest, nil
}

func runNixPrefetchDocker(ctx context.Context, imageName, digest, finalName, finalTag string) ([]byte, error) {
	cmd := exec.CommandContext(
		ctx,
		nixPrefetchDockerBin,
		"--quiet",
		"--json",
		"--image-name", imageName,
		"--image-digest", digest,
		"--final-image-name", finalName,
		"--final-image-tag", finalTag,
	)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("running nix-prefetch-docker: %w", err)
	}
	return out, nil
}

func updateContainerBase(ctx context.Context, e updaterEnv) error {
	raw, err := os.ReadFile(e.containerBaseJSON)
	if err != nil {
		return err
	}
	var cfg struct {
		ImageName      string `json:"imageName"`
		ImageDigest    string `json:"imageDigest"`
		FinalImageName string `json:"finalImageName"`
		FinalImageTag  string `json:"finalImageTag"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("parsing %s: %w", e.containerBaseJSON, err)
	}
	if cfg.ImageName == "" || cfg.FinalImageTag == "" {
		return fmt.Errorf("%s missing imageName or finalImageTag", e.containerBaseJSON)
	}

	imageRef := fmt.Sprintf("docker://%s:%s", cfg.ImageName, cfg.FinalImageTag)
	latestDigest, err := e.skopeoDigest(ctx, imageRef)
	if err != nil {
		return err
	}
	if latestDigest == cfg.ImageDigest {
		fmt.Fprintf(e.stdout, "Base image is already up to date: %s\n", cfg.ImageDigest)
		return nil
	}

	prefetched, err := e.prefetchDocker(ctx, cfg.ImageName, latestDigest, cfg.FinalImageName, cfg.FinalImageTag)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(e.containerBaseJSON), "base-image-*.json")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := tmp.Write(prefetched); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, e.containerBaseJSON); err != nil {
		return err
	}

	fmt.Fprintf(e.stdout, "Updated %s: %s -> %s\n", e.containerBaseJSON, cfg.ImageDigest, latestDigest)
	return nil
}

func run(ctx context.Context, target string, args []string, e updaterEnv) error {
	if target == "" {
		if len(args) < 1 {
			return errors.New("usage: pkg-update <antigravity-cli|antigravity-hub|cloudflare-warp|container-base> [version]")
		}
		target = args[0]
		args = args[1:]
	}
	if target == "container-base" {
		if len(args) > 0 {
			return errors.New("container-base does not accept extra arguments")
		}
		return updateContainerBase(ctx, e)
	}
	if len(args) > 1 {
		return fmt.Errorf("too many arguments for %s", target)
	}
	var versionArg string
	if len(args) == 1 {
		versionArg = args[0]
	}

	switch target {
	case "antigravity-cli":
		return updateAntigravityCLI(ctx, versionArg, e)
	case "antigravity-hub":
		return updateAntigravityHub(ctx, versionArg, e)
	case "cloudflare-warp":
		return updateCloudflareWarp(ctx, versionArg, e)
	default:
		return fmt.Errorf("unknown update target %q", target)
	}
}

func main() {
	if err := run(context.Background(), defaultTarget, os.Args[1:], defaultUpdaterEnv()); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

type containerCIEnv struct {
	stdout          io.Writer
	cmdOutput       func(name string, args ...string) ([]byte, error)
	runCmd          func(name string, args ...string) error
	runCmdWithStdin func(stdin string, name string, args ...string) error
	cmdExitCode     func(name string, args ...string) (int, []byte, error)
	httpClient      *http.Client
	getenv          func(string) string
	sleep           func(time.Duration)
	ghcrBaseURL     string
}

func defaultContainerCIEnv() containerCIEnv {
	return containerCIEnv{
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
		runCmdWithStdin: func(stdin string, name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdin = strings.NewReader(stdin)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			return cmd.Run()
		},
		cmdExitCode: func(name string, args ...string) (int, []byte, error) {
			out, err := exec.Command(name, args...).CombinedOutput()
			if err == nil {
				return 0, out, nil
			}
			if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
				return exitErr.ExitCode(), out, nil
			}
			return -1, out, err
		},
		httpClient:  &http.Client{Timeout: 30 * time.Second},
		getenv:      os.Getenv,
		sleep:       time.Sleep,
		ghcrBaseURL: "https://ghcr.io",
	}
}

func runContainerCheckNoPersonalName(args []string) error {
	return containerCheckNoPersonalName(args, defaultContainerCIEnv())
}

func containerCheckNoPersonalName(args []string, e containerCIEnv) error {
	fs := flag.NewFlagSet("container-check-no-personal-name", flag.ContinueOnError)
	image := fs.String("image", "", "Container image reference")
	pattern := fs.String("pattern", "kachick1", "Disallowed personal string pattern")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *image == "" {
		return errors.New("--image is required")
	}

	idBytes, err := e.cmdOutput("podman", "run", "--detach", "--rm", *image)
	if err != nil {
		return fmt.Errorf("starting container %s: %w", *image, err)
	}
	cid := strings.TrimSpace(string(idBytes))
	if cid == "" {
		return errors.New("podman run returned empty container ID")
	}
	defer func() {
		_, _, _ = e.cmdExitCode("podman", "kill", cid)
	}()

	e.sleep(2 * time.Second)

	// ripgrep exits with 1 when no matches are found, 0 on match, and 2 on error.
	code, out, err := e.cmdExitCode(
		"podman", "exec", "--user=visitor", "--workdir=/home/visitor", cid,
		"/home/visitor/.nix-profile/bin/rg", "--hidden", "--follow",
		"--glob=!.local/state", "--glob=!.nix-*", *pattern,
	)
	if err != nil {
		return fmt.Errorf("running rg inside container: %w", err)
	}
	if code != 1 {
		return fmt.Errorf("expected rg exit code 1 (no matches), got %d:\n%s", code, string(out))
	}
	return nil
}

func runContainerCompareGHCR(args []string) error {
	return containerCompareGHCR(context.Background(), args, defaultContainerCIEnv())
}

func containerCompareGHCR(ctx context.Context, args []string, e containerCIEnv) error {
	fs := flag.NewFlagSet("container-compare-ghcr", flag.ContinueOnError)
	image := fs.String("image", "", "Local image reference")
	repoOwner := fs.String("repo-owner", "", "GHCR repository owner")
	imageName := fs.String("image-name", "home", "GHCR image name")
	eventName := fs.String("event", "", "GitHub event name")
	if err := fs.Parse(args); err != nil {
		return err
	}

	outputPath := e.getenv("GITHUB_OUTPUT")

	// Always push on manual workflow_dispatch and staging PR runs.
	if *eventName == "workflow_dispatch" || *eventName == "pull_request" {
		return appendGitHubOutput(outputPath, e.stdout, "should_push", "true")
	}
	if *image == "" || *repoOwner == "" {
		return errors.New("--image and --repo-owner are required")
	}

	inspectOut, err := e.cmdOutput("podman", "inspect", *image)
	if err != nil {
		return fmt.Errorf("inspecting local image %s: %w", *image, err)
	}
	var inspected []struct {
		RootFS struct {
			Layers []string `json:"Layers"`
		} `json:"RootFS"`
	}
	if err := json.Unmarshal(inspectOut, &inspected); err != nil || len(inspected) == 0 {
		return fmt.Errorf("parsing podman inspect output for %s", *image)
	}
	localLayers := inspected[0].RootFS.Layers

	remoteLayers, ok := fetchGHCRLatestDiffIDs(ctx, e.httpClient, e.ghcrBaseURL, *repoOwner, *imageName)
	if ok && len(remoteLayers) > 0 && slices.Equal(localLayers, remoteLayers) {
		fmt.Fprintln(e.stdout, "Image layers match ghcr.io latest; skipping push.")
		return appendGitHubOutput(outputPath, e.stdout, "should_push", "false")
	}
	return appendGitHubOutput(outputPath, e.stdout, "should_push", "true")
}

func fetchGHCRLatestDiffIDs(ctx context.Context, client *http.Client, baseURL, owner, imageName string) ([]string, bool) {
	base := strings.TrimRight(baseURL, "/")

	tokenResp, err := doGET(ctx, client, fmt.Sprintf("%s/token?scope=repository:%s/%s:pull", base, owner, imageName), nil)
	if err != nil {
		return nil, false
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(tokenResp, &tok); err != nil || tok.Token == "" {
		return nil, false
	}

	manifestResp, err := doGET(ctx, client, fmt.Sprintf("%s/v2/%s/%s/manifests/latest", base, owner, imageName), map[string]string{
		"Authorization": "Bearer " + tok.Token,
		"Accept":        "application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json",
	})
	if err != nil {
		return nil, false
	}
	var manifest struct {
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
	}
	if err := json.Unmarshal(manifestResp, &manifest); err != nil || manifest.Config.Digest == "" {
		return nil, false
	}

	blobResp, err := doGET(ctx, client, fmt.Sprintf("%s/v2/%s/%s/blobs/%s", base, owner, imageName, manifest.Config.Digest), map[string]string{
		"Authorization": "Bearer " + tok.Token,
	})
	if err != nil {
		return nil, false
	}
	var cfg struct {
		RootFS struct {
			DiffIDs []string `json:"diff_ids"`
		} `json:"rootfs"`
	}
	if err := json.Unmarshal(blobResp, &cfg); err != nil {
		return nil, false
	}
	return cfg.RootFS.DiffIDs, true
}

func doGET(ctx context.Context, client *http.Client, rawURL string, headers map[string]string) ([]byte, error) {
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
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func runContainerPushGHCR(args []string) error {
	return containerPushGHCR(args, defaultContainerCIEnv())
}

func containerPushGHCR(args []string, e containerCIEnv) error {
	fs := flag.NewFlagSet("container-push-ghcr", flag.ContinueOnError)
	registry := fs.String("registry", "", "GHCR base registry (e.g. ghcr.io/kachick)")
	imageName := fs.String("image-name", "home", "Container image name")
	refTag := fs.String("ref-tag", "", "Local source tag")
	tagsCSV := fs.String("tags", "", "Comma-separated tags to push")
	repoOwner := fs.String("repo-owner", "", "GHCR repository owner")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *registry == "" || *refTag == "" || *tagsCSV == "" || *repoOwner == "" {
		return errors.New("--registry, --ref-tag, --tags, and --repo-owner are required")
	}
	token := e.getenv("GITHUB_TOKEN")
	if token == "" {
		return errors.New("GITHUB_TOKEN is required")
	}

	digestFile, err := os.CreateTemp("", "podman-digest-*")
	if err != nil {
		return err
	}
	digestPath := digestFile.Name()
	_ = digestFile.Close()
	defer os.Remove(digestPath)

	for rawTag := range strings.SplitSeq(*tagsCSV, ",") {
		tag := strings.TrimSpace(rawTag)
		if tag == "" {
			continue
		}
		fullName := fmt.Sprintf("%s/%s:%s", strings.TrimRight(*registry, "/"), *imageName, tag)
		if err := e.runCmd("podman", "tag", fmt.Sprintf("%s:%s", *imageName, *refTag), fullName); err != nil {
			return err
		}
		// Using --creds avoids podman login state; --digestfile captures the digest for the next step.
		if err := e.runCmd(
			"podman", "push",
			"--compression-format=zstd",
			fmt.Sprintf("--creds=%s:%s", *repoOwner, token),
			"--digestfile="+digestPath,
			fullName,
		); err != nil {
			return err
		}
	}

	digestBytes, err := os.ReadFile(digestPath)
	if err != nil {
		return fmt.Errorf("reading digest file: %w", err)
	}
	digest := strings.TrimSpace(string(digestBytes))
	return appendGitHubOutput(e.getenv("GITHUB_OUTPUT"), e.stdout, "digest", digest)
}

func runContainerInspectPackage(args []string) error {
	return containerInspectPackage(args, defaultContainerCIEnv())
}

func containerInspectPackage(args []string, e containerCIEnv) error {
	fs := flag.NewFlagSet("container-inspect-package", flag.ContinueOnError)
	repoOwner := fs.String("repo-owner", "", "GitHub user owning the package")
	imageName := fs.String("image-name", "home", "Container package name")
	digest := fs.String("digest", "", "Pushed image digest")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *repoOwner == "" || *digest == "" {
		return errors.New("--repo-owner and --digest are required")
	}

	out, err := e.cmdOutput(
		"gh", "api", "--paginate",
		"-H", "Accept: application/vnd.github+json",
		"-H", "X-GitHub-Api-Version: 2022-11-28",
		fmt.Sprintf("/users/%s/packages/container/%s/versions", *repoOwner, *imageName),
	)
	if err != nil {
		return fmt.Errorf("querying GHCR package versions: %w", err)
	}

	matchedJSON, err := extractMatchingPackageVersionJSON(out, *digest)
	if err != nil {
		return err
	}

	outputPath := e.getenv("GITHUB_OUTPUT")
	block := "json<<JSON\n" + matchedJSON + "\nJSON\n"
	if e.stdout != nil {
		_, _ = io.WriteString(e.stdout, block)
	}
	if outputPath == "" {
		return nil
	}
	f, err := os.OpenFile(outputPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(block)
	return err
}

func extractMatchingPackageVersionJSON(versionsJSON []byte, digest string) (string, error) {
	var versions []map[string]any
	if err := json.Unmarshal(versionsJSON, &versions); err != nil {
		return "", fmt.Errorf("parsing package versions JSON: %w", err)
	}
	for _, v := range versions {
		if name, ok := v["name"].(string); ok && name == digest {
			encoded, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			var pretty bytes.Buffer
			if err := prettyPrintJSON(&pretty, encoded); err == nil {
				return pretty.String(), nil
			}
			return string(encoded), nil
		}
	}
	return "", nil
}

func prettyPrintJSON(dst *bytes.Buffer, raw []byte) error {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	out, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dst.Write(out)
	return nil
}

func runContainerCommentPR(args []string) error {
	return containerCommentPR(args, defaultContainerCIEnv())
}

func containerCommentPR(args []string, e containerCIEnv) error {
	fs := flag.NewFlagSet("container-comment-pr", flag.ContinueOnError)
	prNumber := fs.String("pr-number", "", "Pull request number")
	headSHA := fs.String("head-sha", "", "Pull request head commit SHA")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *prNumber == "" || *headSHA == "" {
		return errors.New("--pr-number and --head-sha are required")
	}

	pkgJSON := strings.TrimSpace(e.getenv("PACKAGE_JSON"))
	body := fmt.Sprintf(`⬢🦭 Staging container-image has been deployed 🚀\
You can test the interactive shell 🐚 as follows.

`+"```bash"+`
nix run 'github:kachick/dotfiles/%s#container-sandbox' -- --ghcr '%s'
`+"```"+`

The package detail

`+"```json"+`
%s
`+"```"+`

This image will be automatically 🤖 removed from ghcr.io 🗑️ if you merged/closed this PR 😌
`, *headSHA, *headSHA, pkgJSON)

	return e.runCmdWithStdin(body, "gh", "pr", "comment", *prNumber, "--body-file", "-")
}

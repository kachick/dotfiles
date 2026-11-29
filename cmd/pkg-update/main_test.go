package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateAntigravityCLI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			_, _ = w.Write([]byte("1.6.0\n"))
		case "/1.6.0/manifest.json":
			_, _ = w.Write([]byte(`{
				"platforms": {
					"linux-x64": {"url": "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.0-9999/linux-x64/cli_linux_x64.tar.gz"},
					"linux-arm": {"url": "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.0-9999/linux-arm/cli_linux_arm64.tar.gz"},
					"darwin-arm": {"url": "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.0-9999/darwin-arm/cli_mac_arm64.tar.gz"}
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pkgFile := filepath.Join(t.TempDir(), "package.nix")
	initial := `let
  version = "1.5.20";
  buildId = "1111";
  sourceData = {
    x86_64-linux = fetchurl {
      url = "old-x64";
      hash = "sha256-old1";
    };
    aarch64-linux = fetchurl {
      url = "old-arm";
      hash = "sha256-old2";
    };
    aarch64-darwin = fetchurl {
      url = "old-mac";
      hash = "sha256-old3";
    };
  };
in {}`
	if err := os.WriteFile(pkgFile, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	e := defaultUpdaterEnv()
	e.stdout = &stdout
	e.httpClient = srv.Client()
	e.antigravityCLIBaseURL = srv.URL
	e.antigravityCLIPackage = pkgFile
	e.prefetch = func(_ context.Context, rawURL string) (string, error) {
		switch {
		case strings.Contains(rawURL, "linux-x64"):
			return "sha256-new-x64", nil
		case strings.Contains(rawURL, "linux-arm"):
			return "sha256-new-arm", nil
		default:
			return "sha256-new-mac", nil
		}
	}

	if err := run(context.Background(), "antigravity-cli", nil, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	gotBytes, err := os.ReadFile(pkgFile)
	if err != nil {
		t.Fatal(err)
	}
	got := string(gotBytes)
	for _, want := range []string{
		`version = "1.6.0";`,
		`buildId = "9999";`,
		`hash = "sha256-new-x64";`,
		`hash = "sha256-new-arm";`,
		`hash = "sha256-new-mac";`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("updated package.nix missing %q:\n%s", want, got)
		}
	}
}

func TestUpdateAntigravityHub(t *testing.T) {
	t.Run("rejects mismatched Linux and macOS releases", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/latest-x64-linux.yml":
				_, _ = w.Write([]byte("version: 2.37.0\nfiles:\n  - url: https://storage.googleapis.com/antigravity-public/antigravity-hub/2.37.0-2222/linux-x64/Antigravity.tar.gz\n"))
			case "/latest-arm64-mac.yml":
				_, _ = w.Write([]byte("version: 2.36.0\nfiles:\n  - url: https://storage.googleapis.com/antigravity-public/antigravity-hub/2.36.0-1111/darwin-arm/Antigravity.zip\n"))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		e := defaultUpdaterEnv()
		e.stdout = &bytes.Buffer{}
		e.httpClient = srv.Client()
		e.antigravityHubManifest = srv.URL

		err := run(context.Background(), "antigravity-hub", nil, e)
		if err == nil || !strings.Contains(err.Error(), "differ") {
			t.Fatalf("expected mismatch error, got %v", err)
		}
	})

	t.Run("updates version, buildId, and platform hashes when releases match", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/latest-x64-linux.yml":
				_, _ = w.Write([]byte("version: '2.37.0'\nfiles:\n  - url: https://storage.googleapis.com/antigravity-public/antigravity-hub/2.37.0-2222/linux-x64/Antigravity.tar.gz\n"))
			case "/latest-arm64-mac.yml":
				_, _ = w.Write([]byte("version: 2.37.0\nfiles:\n  - url: https://storage.googleapis.com/antigravity-public/antigravity-hub/2.37.0-2222/darwin-arm/Antigravity.zip\n"))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		pkgFile := filepath.Join(t.TempDir(), "package.nix")
		initial := `let
  version = "2.36.0";
  buildId = "1111";
  sourceData = {
    x86_64-linux = fetchurl {
      url = "old";
      hash = "sha256-a";
    };
    aarch64-linux = fetchurl {
      url = "old";
      hash = "sha256-b";
    };
    aarch64-darwin = fetchurl {
      url = "old";
      hash = "sha256-c";
    };
  };
in {}`
		if err := os.WriteFile(pkgFile, []byte(initial), 0o644); err != nil {
			t.Fatal(err)
		}

		e := defaultUpdaterEnv()
		e.stdout = &bytes.Buffer{}
		e.httpClient = srv.Client()
		e.antigravityHubManifest = srv.URL
		e.antigravityHubDownload = "https://example.invalid/hub"
		e.antigravityHubPackage = pkgFile
		e.prefetch = func(_ context.Context, rawURL string) (string, error) {
			switch {
			case strings.Contains(rawURL, "linux-x64"):
				return "sha256-hub-x64", nil
			case strings.Contains(rawURL, "linux-arm"):
				return "sha256-hub-arm", nil
			default:
				return "sha256-hub-mac", nil
			}
		}

		if err := run(context.Background(), "antigravity-hub", nil, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		gotBytes, err := os.ReadFile(pkgFile)
		if err != nil {
			t.Fatal(err)
		}
		got := string(gotBytes)
		for _, want := range []string{
			`version = "2.37.0";`,
			`buildId = "2222";`,
			`hash = "sha256-hub-x64";`,
			`hash = "sha256-hub-arm";`,
			`hash = "sha256-hub-mac";`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("updated package.nix missing %q:\n%s", want, got)
			}
		}
	})
}

func TestUpdateCloudflareWarp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"tree": [
				{"path": "src/content/warp-releases/linux/ga/2026.8.2115.0.yaml"},
				{"path": "src/content/warp-releases/linux/ga/2026.10.100.0.yaml"},
				{"path": "src/content/warp-releases/linux/beta/2027.1.0.0.yaml"}
			]
		}`))
	}))
	defer srv.Close()

	pkgFile := filepath.Join(t.TempDir(), "package.nix")
	initial := `let
  version = "2026.8.2115.0";
in
pkgs.cloudflare-warp.overrideAttrs (previousAttrs: {
  inherit version;
  src = fetchurl {
    url = "https://downloads.cloudflareclient.com/v1/download/noble-intel/version/${version}";
    hash = "sha256-old";
  };
})`
	if err := os.WriteFile(pkgFile, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	e := defaultUpdaterEnv()
	e.stdout = &bytes.Buffer{}
	e.httpClient = srv.Client()
	e.cloudflareDocsTreesURL = srv.URL
	e.cloudflareWarpPackage = pkgFile
	e.prefetch = func(_ context.Context, rawURL string) (string, error) {
		if !strings.HasSuffix(rawURL, "/2026.10.100.0") {
			t.Fatalf("unexpected prefetch URL: %s", rawURL)
		}
		return "sha256-new-warp", nil
	}

	if err := run(context.Background(), "cloudflare-warp", nil, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	gotBytes, err := os.ReadFile(pkgFile)
	if err != nil {
		t.Fatal(err)
	}
	got := string(gotBytes)
	if !strings.Contains(got, `version = "2026.10.100.0";`) || !strings.Contains(got, `hash = "sha256-new-warp";`) {
		t.Fatalf("unexpected updated package.nix:\n%s", got)
	}
}

func TestUpdateContainerBase(t *testing.T) {
	initial := `{
  "imageName": "ghcr.io/kachick/ubuntu-26.04-systemd",
  "imageDigest": "sha256:old",
  "hash": "sha256-old",
  "finalImageName": "ghcr.io/kachick/ubuntu-26.04-systemd",
  "finalImageTag": "latest"
}
`

	t.Run("skips prefetch when digest is already up to date", func(t *testing.T) {
		baseJSON := filepath.Join(t.TempDir(), "base-image.json")
		if err := os.WriteFile(baseJSON, []byte(initial), 0o644); err != nil {
			t.Fatal(err)
		}

		var stdout bytes.Buffer
		e := defaultUpdaterEnv()
		e.stdout = &stdout
		e.containerBaseJSON = baseJSON
		e.skopeoDigest = func(_ context.Context, imageRef string) (string, error) {
			if imageRef != "docker://ghcr.io/kachick/ubuntu-26.04-systemd:latest" {
				t.Fatalf("unexpected imageRef %q", imageRef)
			}
			return "sha256:old", nil
		}
		e.prefetchDocker = func(_ context.Context, _, _, _, _ string) ([]byte, error) {
			t.Fatal("prefetchDocker should not be called when already up to date")
			return nil, nil
		}

		if err := run(context.Background(), "container-base", nil, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(stdout.String(), "already up to date") {
			t.Fatalf("expected skip message, got %q", stdout.String())
		}
	})

	t.Run("writes prefetched json atomically when digest changes", func(t *testing.T) {
		baseJSON := filepath.Join(t.TempDir(), "base-image.json")
		if err := os.WriteFile(baseJSON, []byte(initial), 0o644); err != nil {
			t.Fatal(err)
		}

		const updatedContent = "{\"imageDigest\":\"sha256:new\"}\n"
		e := defaultUpdaterEnv()
		e.stdout = &bytes.Buffer{}
		e.containerBaseJSON = baseJSON
		e.skopeoDigest = func(_ context.Context, _ string) (string, error) {
			return "sha256:new", nil
		}
		e.prefetchDocker = func(_ context.Context, imageName, digest, finalName, finalTag string) ([]byte, error) {
			if imageName != "ghcr.io/kachick/ubuntu-26.04-systemd" || digest != "sha256:new" || finalName != imageName || finalTag != "latest" {
				t.Fatalf("unexpected prefetch args: %q %q %q %q", imageName, digest, finalName, finalTag)
			}
			return []byte(updatedContent), nil
		}

		if err := run(context.Background(), "container-base", nil, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		got, err := os.ReadFile(baseJSON)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != updatedContent {
			t.Fatalf("base-image.json = %q, want %q", string(got), updatedContent)
		}
	})
}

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
	"time"
)

func TestContainerCheckNoPersonalName(t *testing.T) {
	t.Run("passes when rg exits with code 1 and kills container", func(t *testing.T) {
		killed := ""
		e := defaultContainerCIEnv()
		e.sleep = func(time.Duration) {}
		e.cmdOutput = func(name string, args ...string) ([]byte, error) {
			return []byte("cid-99\n"), nil
		}
		e.cmdExitCode = func(name string, args ...string) (int, []byte, error) {
			if name == "podman" && len(args) >= 2 && args[0] == "kill" {
				killed = args[1]
				return 0, nil, nil
			}
			return 1, nil, nil
		}

		if err := containerCheckNoPersonalName([]string{"--image", "home:ref"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if killed != "cid-99" {
			t.Fatalf("killed = %q, want %q", killed, "cid-99")
		}
	})

	t.Run("fails when rg finds a match (exit code 0)", func(t *testing.T) {
		e := defaultContainerCIEnv()
		e.sleep = func(time.Duration) {}
		e.cmdOutput = func(string, ...string) ([]byte, error) {
			return []byte("cid-100\n"), nil
		}
		e.cmdExitCode = func(name string, args ...string) (int, []byte, error) {
			if len(args) > 0 && args[0] == "kill" {
				return 0, nil, nil
			}
			return 0, []byte("leaked match"), nil
		}

		if err := containerCheckNoPersonalName([]string{"--image", "home:ref"}, e); err == nil {
			t.Fatal("expected error when rg exits 0, got nil")
		}
	})
}

func TestContainerCompareGHCR(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_, _ = w.Write([]byte(`{"token":"tok"}`))
		case "/v2/kachick/home/manifests/latest":
			_, _ = w.Write([]byte(`{"config":{"digest":"sha256:cfg"}}`))
		case "/v2/kachick/home/blobs/sha256:cfg":
			_, _ = w.Write([]byte(`{"rootfs":{"diff_ids":["sha256:a","sha256:b"]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Run("sets should_push=false when layers match", func(t *testing.T) {
		outFile := filepath.Join(t.TempDir(), "gh_out")
		e := defaultContainerCIEnv()
		e.stdout = &bytes.Buffer{}
		e.httpClient = srv.Client()
		e.ghcrBaseURL = srv.URL
		e.getenv = func(k string) string {
			if k == "GITHUB_OUTPUT" {
				return outFile
			}
			return ""
		}
		e.cmdOutput = func(string, ...string) ([]byte, error) {
			return []byte(`[{"RootFS":{"Layers":["sha256:a","sha256:b"]}}]`), nil
		}

		err := containerCompareGHCR(context.Background(), []string{
			"--image", "home:ref", "--repo-owner", "kachick", "--image-name", "home", "--event", "push",
		}, e)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "should_push=false\n" {
			t.Fatalf("GITHUB_OUTPUT = %q, want should_push=false", string(got))
		}
	})

	t.Run("always pushes on pull_request without querying GHCR", func(t *testing.T) {
		outFile := filepath.Join(t.TempDir(), "gh_out")
		e := defaultContainerCIEnv()
		e.stdout = &bytes.Buffer{}
		e.getenv = func(k string) string {
			if k == "GITHUB_OUTPUT" {
				return outFile
			}
			return ""
		}

		err := containerCompareGHCR(context.Background(), []string{"--event", "pull_request"}, e)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "should_push=true\n" {
			t.Fatalf("GITHUB_OUTPUT = %q, want should_push=true", string(got))
		}
	})
}

func TestContainerCommentPR(t *testing.T) {
	var capturedBody string
	var capturedArgs []string
	e := defaultContainerCIEnv()
	e.getenv = func(k string) string {
		if k == "PACKAGE_JSON" {
			return `{"name":"sha256:abc"}`
		}
		return ""
	}
	e.runCmdWithStdin = func(stdin, name string, args ...string) error {
		capturedBody = stdin
		capturedArgs = append([]string{name}, args...)
		return nil
	}

	if err := containerCommentPR([]string{"--pr-number", "42", "--head-sha", "deadbeef"}, e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(capturedBody, "deadbeef#container-sandbox") || !strings.Contains(capturedBody, `{"name":"sha256:abc"}`) {
		t.Fatalf("unexpected comment body:\n%s", capturedBody)
	}
	if len(capturedArgs) < 4 || capturedArgs[0] != "gh" || capturedArgs[3] != "42" {
		t.Fatalf("unexpected gh args: %v", capturedArgs)
	}
}

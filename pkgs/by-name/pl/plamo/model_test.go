package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestRunEnsureModel(t *testing.T) {
	payload := []byte("fake-gguf-model-payload")
	wantHash := sha256Hex(payload)

	t.Run("downloads, verifies, and reuses valid cache offline", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			_, _ = w.Write(payload)
		}))
		defer srv.Close()

		dest := filepath.Join(t.TempDir(), "models", "test.gguf")
		var stdout, stderr bytes.Buffer
		err := run("plamo", []string{
			"ensure-model",
			"--path", dest,
			"--url", srv.URL + "/model.gguf",
			"--sha256", wantHash,
			"--print-path",
		}, strings.NewReader(""), &stdout, &stderr)
		if err != nil {
			t.Fatalf("first ensure-model failed: %v (stderr: %s)", err, stderr.String())
		}
		if strings.TrimSpace(stdout.String()) != dest {
			t.Errorf("stdout = %q, want %q", stdout.String(), dest+"\n")
		}
		if got := hits.Load(); got != 1 {
			t.Fatalf("download hits = %d, want 1", got)
		}

		gotData, err := os.ReadFile(dest)
		if err != nil {
			t.Fatalf("read downloaded model: %v", err)
		}
		if !bytes.Equal(gotData, payload) {
			t.Errorf("downloaded payload mismatch")
		}

		// Close server to confirm cached model passes verification without network access.
		srv.Close()
		stdout.Reset()
		stderr.Reset()
		err = run("plamo", []string{
			"ensure-model",
			"--path", dest,
			"--url", srv.URL + "/model.gguf",
			"--sha256", wantHash,
			"--print-path",
		}, strings.NewReader(""), &stdout, &stderr)
		if err != nil {
			t.Fatalf("second ensure-model failed offline: %v", err)
		}
		if strings.TrimSpace(stdout.String()) != dest {
			t.Errorf("second stdout = %q, want %q", stdout.String(), dest+"\n")
		}
	})

	t.Run("rejects mismatched SHA-256 without leaving partial file", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("tampered-payload"))
		}))
		defer srv.Close()

		dir := t.TempDir()
		dest := filepath.Join(dir, "test.gguf")
		var stdout, stderr bytes.Buffer
		err := run("plamo", []string{
			"ensure-model",
			"--path", dest,
			"--url", srv.URL + "/model.gguf",
			"--sha256", wantHash,
		}, strings.NewReader(""), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
			t.Fatalf("expected SHA-256 mismatch error, got: %v", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read temp dir: %v", err)
		}
		if len(entries) != 0 {
			t.Errorf("expected no leftover files after failed verification, found %d", len(entries))
		}
	})

	t.Run("re-downloads when cached file is corrupted", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			_, _ = w.Write(payload)
		}))
		defer srv.Close()

		dest := filepath.Join(t.TempDir(), "test.gguf")
		if err := os.WriteFile(dest, []byte("corrupted"), 0o600); err != nil {
			t.Fatalf("seed corrupted file: %v", err)
		}

		var stdout, stderr bytes.Buffer
		err := run("plamo", []string{
			"ensure-model",
			"--path", dest,
			"--url", srv.URL + "/model.gguf",
			"--sha256", wantHash,
		}, strings.NewReader(""), &stdout, &stderr)
		if err != nil {
			t.Fatalf("ensure-model recovery failed: %v", err)
		}
		if got := hits.Load(); got != 1 {
			t.Fatalf("download hits = %d, want 1", got)
		}
		gotData, err := os.ReadFile(dest)
		if err != nil {
			t.Fatalf("read recovered model: %v", err)
		}
		if !bytes.Equal(gotData, payload) {
			t.Errorf("recovered payload mismatch")
		}
	})

	t.Run("rejects invalid SHA-256 format", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		err := run("plamo", []string{
			"ensure-model",
			"--path", filepath.Join(t.TempDir(), "test.gguf"),
			"--url", "http://127.0.0.1:1/model.gguf",
			"--sha256", "not-a-hash",
		}, strings.NewReader(""), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "invalid SHA-256") {
			t.Fatalf("expected invalid SHA-256 error, got: %v", err)
		}
	})

	t.Run("uses XDG_CACHE_HOME when --path is omitted", func(t *testing.T) {
		cacheRoot := t.TempDir()
		t.Setenv("XDG_CACHE_HOME", cacheRoot)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(payload)
		}))
		defer srv.Close()

		var stdout, stderr bytes.Buffer
		err := run("plamo", []string{
			"ensure-model",
			"--url", srv.URL + "/model.gguf",
			"--sha256", wantHash,
			"--print-path",
		}, strings.NewReader(""), &stdout, &stderr)
		if err != nil {
			t.Fatalf("ensure-model default path failed: %v", err)
		}
		wantPath := filepath.Join(cacheRoot, "plamo", "models", defaultModelFileName)
		if strings.TrimSpace(stdout.String()) != wantPath {
			t.Errorf("stdout = %q, want %q", stdout.String(), wantPath+"\n")
		}
	})
}

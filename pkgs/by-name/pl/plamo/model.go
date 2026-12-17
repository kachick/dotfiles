package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// Pinned commit and LFS SHA-256 of pfnet/plamo-3-translate-0.8b-GGUF.
	// Runtime download keeps the unfree ~546 MiB weights out of the Nix store and public CI caches.
	defaultModelRevision = "437115d67f543bcf630eac1cdc0735f8cdee4b2e"
	defaultModelFileName = "plamo-3-translate-0.8b-Q4_K_M.gguf"
	defaultModelURL      = "https://huggingface.co/pfnet/plamo-3-translate-0.8b-GGUF/resolve/" + defaultModelRevision + "/" + defaultModelFileName
	defaultModelSHA256   = "70891ec70dc7ab4205745a38307867c2881b99239f20327927633abfe4bc9ec6"
)

func defaultModelPath() (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolve user cache dir: %w", err)
	}
	return filepath.Join(cacheDir, "plamo", "models", defaultModelFileName), nil
}

func normalizeSHA256(raw string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if len(normalized) != sha256.Size*2 {
		return "", fmt.Errorf("invalid SHA-256 length: got %d hex chars, want %d", len(normalized), sha256.Size*2)
	}
	if _, err := hex.DecodeString(normalized); err != nil {
		return "", fmt.Errorf("invalid SHA-256 hex: %w", err)
	}
	return normalized, nil
}

func verifyFileSHA256(path, expectedHex string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return false, err
	}
	actualHex := hex.EncodeToString(hasher.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(actualHex), []byte(expectedHex)) == 1, nil
}

func ensureModel(ctx context.Context, client *http.Client, modelURL, destPath, expectedSHA256 string, stderr io.Writer) error {
	expectedHex, err := normalizeSHA256(expectedSHA256)
	if err != nil {
		return err
	}
	if strings.TrimSpace(modelURL) == "" {
		return errors.New("model URL must not be empty")
	}
	if strings.TrimSpace(destPath) == "" {
		return errors.New("model path must not be empty")
	}

	if info, err := os.Stat(destPath); err == nil {
		if info.IsDir() {
			return fmt.Errorf("model path %s is a directory", destPath)
		}
		ok, err := verifyFileSHA256(destPath, expectedHex)
		if err != nil {
			return fmt.Errorf("verify cached model %s: %w", destPath, err)
		}
		if ok {
			return nil
		}
		fmt.Fprintf(stderr, "Cached model at %s failed SHA-256 check; re-downloading.\n", destPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat model path %s: %w", destPath, err)
	}

	parentDir := filepath.Dir(destPath)
	if err := os.MkdirAll(parentDir, 0o700); err != nil {
		return fmt.Errorf("create model cache dir %s: %w", parentDir, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelURL, nil)
	if err != nil {
		return fmt.Errorf("create download request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download model from %s: %w", modelURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download model from %s: unexpected HTTP status %d", modelURL, resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp(parentDir, ".plamo-model-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary file in %s: %w", parentDir, err)
	}
	tmpPath := tmpFile.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	if _, err := io.Copy(tmpFile, io.TeeReader(resp.Body, hasher)); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write model file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temporary model file: %w", err)
	}

	actualHex := hex.EncodeToString(hasher.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(actualHex), []byte(expectedHex)) != 1 {
		return fmt.Errorf("model SHA-256 mismatch: got %s, want %s", actualHex, expectedHex)
	}

	if err := os.Rename(tmpPath, destPath); err != nil {
		return fmt.Errorf("move verified model into place: %w", err)
	}
	committed = true
	return nil
}

func runEnsureModel(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("plamo ensure-model", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var destPath, modelURL, expectedSHA256 string
	var printPath bool
	fs.StringVar(&destPath, "path", "", "Destination path for the verified GGUF model (default: $XDG_CACHE_HOME/plamo/models/...)")
	fs.StringVar(&modelURL, "url", defaultModelURL, "Pinned URL to download the GGUF model from")
	fs.StringVar(&expectedSHA256, "sha256", defaultModelSHA256, "Expected lowercase SHA-256 hex digest of the GGUF model")
	fs.BoolVar(&printPath, "print-path", false, "Print the verified model path to stdout after completion")

	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: plamo ensure-model [OPTIONS]\n\n")
		fmt.Fprintf(stderr, "Download and SHA-256 verify the pinned PLaMo-3-Translate GGUF model.\n\n")
		fmt.Fprintf(stderr, "Options:\n")
		fmt.Fprintf(stderr, "  --path PATH      Destination file path (default: $XDG_CACHE_HOME/plamo/models/%s)\n", defaultModelFileName)
		fmt.Fprintf(stderr, "  --url URL        Pinned model download URL\n")
		fmt.Fprintf(stderr, "  --sha256 HEX     Expected SHA-256 hex digest\n")
		fmt.Fprintf(stderr, "  --print-path     Print the verified model path to stdout\n")
		fmt.Fprintf(stderr, "  --help           Show this help message\n")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments for ensure-model: %s", strings.Join(fs.Args(), " "))
	}

	if destPath == "" {
		var err error
		destPath, err = defaultModelPath()
		if err != nil {
			return err
		}
	}

	// Avoid a short overall http.Client.Timeout because the ~546 MiB model may take minutes on slow links.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	client := &http.Client{Transport: transport}

	if err := ensureModel(context.Background(), client, modelURL, destPath, expectedSHA256, stderr); err != nil {
		return err
	}

	if printPath {
		fmt.Fprintln(stdout, destPath)
	}
	return nil
}

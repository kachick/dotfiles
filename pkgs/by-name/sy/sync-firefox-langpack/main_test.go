package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSyncLangpackAlreadyUpToDate(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "langpack-ja.json")
	orig := "{\n  \"version\": \"162.0\",\n  \"hash\": \"sha256-AAA=\"\n}\n"
	if err := os.WriteFile(cfgPath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	fetched := false
	var stdout, stderr bytes.Buffer
	e := syncEnv{
		stdout:    &stdout,
		stderr:    &stderr,
		readFile:  os.ReadFile,
		writeFile: os.WriteFile,
		evalVersion: func() (string, error) {
			return "162.0", nil
		},
		fetchSRI256: func(_ context.Context, _ string) (string, error) {
			fetched = true
			return "", errors.New("should not fetch")
		},
	}

	changed, err := syncLangpack(context.Background(), cfgPath, false, e)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if changed {
		t.Fatalf("expected changed=false, got true")
	}
	if fetched {
		t.Fatalf("expected no network fetch when already up to date")
	}
}

func TestSyncLangpackUpdatesAndCommits(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "langpack-ja.json")
	orig := "{\n  \"version\": \"161.0\",\n  \"hash\": \"sha256-OLD=\"\n}\n"
	if err := os.WriteFile(cfgPath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	var gotURL string
	var cmds [][]string
	var stdout, stderr bytes.Buffer
	e := syncEnv{
		stdout:    &stdout,
		stderr:    &stderr,
		readFile:  os.ReadFile,
		writeFile: os.WriteFile,
		evalVersion: func() (string, error) {
			return "162.0", nil
		},
		fetchSRI256: func(_ context.Context, rawURL string) (string, error) {
			gotURL = rawURL
			return "sha256-NEW=", nil
		},
		runCmd: func(name string, args ...string) error {
			cmds = append(cmds, append([]string{name}, args...))
			return nil
		},
		cmdExitOK: func(_ string, _ ...string) bool {
			return false
		},
	}

	changed, err := syncLangpack(context.Background(), cfgPath, true, e)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true, got false")
	}
	wantURL := "https://releases.mozilla.org/pub/firefox/releases/162.0/linux-x86_64/xpi/ja.xpi"
	if gotURL != wantURL {
		t.Fatalf("fetched URL = %q, want %q", gotURL, wantURL)
	}

	gotBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	wantContent := "{\n  \"version\": \"162.0\",\n  \"hash\": \"sha256-NEW=\"\n}\n"
	if string(gotBytes) != wantContent {
		t.Fatalf("file content = %q, want %q", string(gotBytes), wantContent)
	}

	wantCmds := [][]string{
		{"git", "add", cfgPath},
		{"git", "commit", "--no-gpg-sign", "-m", defaultCommitMsg},
	}
	if !reflect.DeepEqual(cmds, wantCmds) {
		t.Fatalf("cmds = %+v, want %+v", cmds, wantCmds)
	}
}

func TestSyncLangpackRejectsUnknownJSONFields(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "langpack-ja.json")
	if err := os.WriteFile(cfgPath, []byte(`{"version":"162.0","hash":"sha256-AAA=","extra":true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	e := syncEnv{
		stdout:    &stdout,
		stderr:    &stderr,
		readFile:  os.ReadFile,
		writeFile: os.WriteFile,
		evalVersion: func() (string, error) {
			return "162.0", nil
		},
	}

	_, err := syncLangpack(context.Background(), cfgPath, false, e)
	if err == nil || !strings.Contains(err.Error(), "parsing") {
		t.Fatalf("expected parse error for unknown field, got %v", err)
	}
}

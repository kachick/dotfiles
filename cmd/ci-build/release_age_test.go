package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestHasDraftUntilTrailer(t *testing.T) {
	if !hasDraftUntilTrailer("leaf-markdown-viewer: 1.29.4 -> 1.29.5\n\nDraft-Until: 2027-01-05T05:00:00Z\n") {
		t.Fatal("expected Draft-Until trailer to be detected")
	}
	if hasDraftUntilTrailer("leaf-markdown-viewer: 1.29.4 -> 1.29.5\n\nNormal commit body.\n") {
		t.Fatal("expected normal commit body not to match Draft-Until")
	}
}

func TestEvaluatePackageReleaseAge(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

	t.Run("unfree package skips wait immediately", func(t *testing.T) {
		e := updatePREnv{
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				t.Fatalf("unexpected command: %s %v", name, args)
				return nil, nil
			},
		}
		d, err := evaluatePackageReleaseAge("antigravity-cli", PackageConfig{Update: true, Unfree: true}, now, e)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.Wait || !d.Unfree {
			t.Fatalf("unexpected decision: %+v", d)
		}
	})

	t.Run("minAge none skips wait with note", func(t *testing.T) {
		e := updatePREnv{
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				t.Fatalf("unexpected command: %s %v", name, args)
				return nil, nil
			},
		}
		d, err := evaluatePackageReleaseAge("custom-oss", PackageConfig{Update: true, MinAge: "none", Note: "No upstream timestamp"}, now, e)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.Wait || d.MinAgeDisabledReason != "No upstream timestamp" {
			t.Fatalf("unexpected decision: %+v", d)
		}
		body := formatUpdatePRBody("custom-oss", d)
		if !strings.Contains(body, "Minimum release age check is disabled for this package (No upstream timestamp).") {
			t.Fatalf("unexpected PR body:\n%s", body)
		}
	})

	t.Run("GitHub release younger than 3 days waits in draft", func(t *testing.T) {
		e := updatePREnv{
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				if name == "nix" {
					return []byte(`{"owner":"RivoLink","repo":"leaf","tag":"1.29.5","rev":"refs/tags/1.29.5"}`), nil
				}
				if name == "gh" && len(args) == 4 && args[3] == "repos/RivoLink/leaf/releases/tags/1.29.5" {
					return []byte(`{"published_at":"2027-01-01T12:00:00Z"}`), nil
				}
				t.Fatalf("unexpected command: %s %v", name, args)
				return nil, nil
			},
		}
		d, err := evaluatePackageReleaseAge("leaf-markdown-viewer", PackageConfig{Update: true}, now, e)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantReady := time.Date(2027, 1, 4, 12, 0, 0, 0, time.UTC)
		if !d.Wait || !d.ReadyAt.Equal(wantReady) {
			t.Fatalf("unexpected decision: %+v, want Wait=true ReadyAt=%s", d, wantReady)
		}
		body := formatUpdatePRBody("leaf-markdown-viewer", d)
		for _, want := range []string{
			"Release published: `2027-01-01T12:00:00Z`",
			"Minimum release age: 3 days",
			"Scheduled to mark ready on or after: `2027-01-04T12:00:00Z`",
			"stays in draft",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("PR body missing %q:\n%s", want, body)
			}
		}
	})

	t.Run("GitHub tag-only release falls back to commit date and marks ready after 3 days", func(t *testing.T) {
		e := updatePREnv{
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				if name == "nix" {
					return []byte(`{"owner":"FilenCloudDienste","repo":"filen-rs","tag":"filen-cli@v0.3.1","rev":"refs/tags/filen-cli@v0.3.1"}`), nil
				}
				if name == "gh" && len(args) == 4 && strings.Contains(args[3], "/releases/tags/") {
					return nil, errors.New("HTTP 404")
				}
				if name == "gh" && len(args) == 4 && args[3] == "repos/FilenCloudDienste/filen-rs/commits/filen-cli@v0.3.1" {
					return []byte(`{"commit":{"committer":{"date":"2026-12-30T12:00:00Z"}}}`), nil
				}
				t.Fatalf("unexpected command: %s %v", name, args)
				return nil, nil
			},
		}
		d, err := evaluatePackageReleaseAge("filen-cli-rs", PackageConfig{Update: true}, now, e)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.Wait {
			t.Fatalf("expected Wait=false at exact 3-day boundary, got %+v", d)
		}
		body := formatUpdatePRBody("filen-cli-rs", d)
		if !strings.Contains(body, "Minimum release age: 3 days (satisfied)") {
			t.Fatalf("unexpected PR body:\n%s", body)
		}
	})

	t.Run("fails closed when release and commit lookup both fail", func(t *testing.T) {
		e := updatePREnv{
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				if name == "nix" {
					return []byte(`{"owner":"RivoLink","repo":"leaf","tag":"1.29.5","rev":"refs/tags/1.29.5"}`), nil
				}
				return nil, errors.New("network error")
			},
		}
		if _, err := evaluatePackageReleaseAge("leaf-markdown-viewer", PackageConfig{Update: true}, now, e); err == nil {
			t.Fatal("expected error when GitHub lookup fails, got nil")
		}
	})
}

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPackagesConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")
	content := `{"packages":{"git-x":{"build":true,"test":true,"update":false,"note":"local"},"cloudflare-warp":{"build":true,"test":true,"update":true,"unfree":true}}}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp list.json: %v", err)
	}

	pf, err := loadPackagesConfig(path)
	if err != nil {
		t.Fatalf("loadPackagesConfig failed: %v", err)
	}

	cfg, ok := pf.Packages["git-x"]
	if !ok {
		t.Fatal("expected git-x in packages")
	}
	if !cfg.Build || !cfg.Test || cfg.Update || cfg.Unfree || cfg.Note != "local" {
		t.Errorf("unexpected git-x config: %+v", cfg)
	}

	warpCfg, ok := pf.Packages["cloudflare-warp"]
	if !ok {
		t.Fatal("expected cloudflare-warp in packages")
	}
	if !warpCfg.Build || !warpCfg.Test || !warpCfg.Update || !warpCfg.Unfree {
		t.Errorf("unexpected cloudflare-warp config: %+v", warpCfg)
	}
}

func TestLoadPackagesConfigRejectsUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")
	content := `{"packages":{"git-x":{"build":true,"test":true,"update":false,"typo":true}}}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp list.json: %v", err)
	}

	if _, err := loadPackagesConfig(path); err == nil {
		t.Fatal("expected error for unknown field, got nil")
	}
}

func TestLoadPackagesConfigMinAgeValidation(t *testing.T) {
	t.Run("accepts minAge none with note on OSS update package", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "list.json")
		content := `{"packages":{"foo":{"build":true,"test":true,"update":true,"minAge":"none","note":"Non-GitHub tarball without release timestamp"}}}`
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		pf, err := loadPackagesConfig(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if pf.Packages["foo"].MinAge != "none" {
			t.Fatalf("MinAge = %q, want none", pf.Packages["foo"].MinAge)
		}
	})

	cases := []struct {
		name    string
		content string
	}{
		{
			name:    "unknown minAge value",
			content: `{"packages":{"foo":{"build":true,"test":true,"update":true,"minAge":"7d","note":"reason"}}}`,
		},
		{
			name:    "minAge none without note",
			content: `{"packages":{"foo":{"build":true,"test":true,"update":true,"minAge":"none"}}}`,
		},
		{
			name:    "minAge none on unfree package",
			content: `{"packages":{"foo":{"build":true,"test":true,"update":true,"unfree":true,"minAge":"none","note":"unfree"}}}`,
		},
		{
			name:    "minAge none on non-updating package",
			content: `{"packages":{"foo":{"build":true,"test":true,"update":false,"minAge":"none","note":"unused"}}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "list.json")
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := loadPackagesConfig(path); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestReplaceMarkedBlock(t *testing.T) {
	orig := `
prefix:
  steps:
    # BEGIN MANAGED PACKAGES
    - old-step-1
    - old-step-2
    # END MANAGED PACKAGES
suffix: value
`

	newBlock := "    - new-step-1\n    - new-step-2"
	expected := `
prefix:
  steps:
    # BEGIN MANAGED PACKAGES
    - new-step-1
    - new-step-2
    # END MANAGED PACKAGES
suffix: value
`

	got, err := replaceMarkedBlock(orig, newBlock)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got != expected {
		t.Errorf("expected:\n%s\ngot:\n%s", expected, got)
	}
}

func TestReplaceMarkedBlockErrors(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{
			name:    "missing begin marker",
			content: "foo\n# END MANAGED PACKAGES\nbar",
		},
		{
			name:    "missing end marker",
			content: "foo\n# BEGIN MANAGED PACKAGES\nbar",
		},
		{
			name:    "reversed markers",
			content: "foo\n# END MANAGED PACKAGES\n# BEGIN MANAGED PACKAGES\nbar",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := replaceMarkedBlock(tt.content, "dummy")
			if err == nil {
				t.Errorf("expected error for %s, but got nil", tt.name)
			}
		})
	}
}

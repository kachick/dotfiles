package repocheck

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckWorkflowPathsJSON(t *testing.T) {
	okJSON := []byte(`{"push":{"paths":["flake.nix","cmd/**"]},"pull_request":{"paths":["flake.nix","cmd/**"]}}`)
	if err := checkWorkflowPathsJSON(okJSON); err != nil {
		t.Fatalf("unexpected error for matching paths: %v", err)
	}

	diffJSON := []byte(`{"push":{"paths":["flake.nix","cmd/**"]},"pull_request":{"paths":["flake.nix"]}}`)
	if err := checkWorkflowPathsJSON(diffJSON); err == nil {
		t.Fatal("expected error for mismatched paths, got nil")
	}

	emptyJSON := []byte(`{"push":{"paths":[]},"pull_request":{"paths":[]}}`)
	if err := checkWorkflowPathsJSON(emptyJSON); err == nil {
		t.Fatal("expected error for empty paths, got nil")
	}
}

func TestCheckGoAndDprintVersions(t *testing.T) {
	writeFiles := func(t *testing.T, root, rootGo, winitGo, dprintLang, globalPluginVer string) {
		t.Helper()
		files := map[string]string{
			"go.mod":                     "module example.com/test\n\ngo " + rootGo + "\n",
			"cmd/winit-reg/go.mod":       "module example.com/test/winit\n\ngo " + winitGo + "\n",
			"dprint.jsonc":               `{"gofumpt":{"langVersion":"` + dprintLang + `"},"plugins":["npm:@dprint/json@0.25.2"]}`,
			"config/dprint/dprint.jsonc": "{\n  // comment with \"http://example.com\"\n  \"plugins\": [\"npm:@dprint/json@" + globalPluginVer + "\", \"npm:@dprint/ruff@0.11.2\"]\n}\n",
			"pkgs/by-name/dp/dprint-global-plugin-cache/hashes.json": `{"npm:@dprint/json@` + globalPluginVer + `":"sha256-AAA=","npm:@dprint/ruff@0.11.2":"sha256-BBB="}`,
		}
		for rel, content := range files {
			full := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", rel, err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatalf("write %s: %v", rel, err)
			}
		}
	}

	t.Run("all match", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, "1.27.3", "1.27.3", "go1.27", "0.25.2")
		if err := CheckGoAndDprintVersions(root); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("winit go.mod mismatch", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, "1.27.3", "1.26.0", "go1.27", "0.25.2")
		if err := CheckGoAndDprintVersions(root); err == nil {
			t.Fatal("expected error for winit-reg go.mod mismatch, got nil")
		}
	})

	t.Run("dprint gofumpt mismatch", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, "1.27.3", "1.27.3", "go1.26", "0.25.2")
		if err := CheckGoAndDprintVersions(root); err == nil {
			t.Fatal("expected error for dprint gofumpt.langVersion mismatch, got nil")
		}
	})

	t.Run("dprint plugin mismatch", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, "1.27.3", "1.27.3", "go1.27", "0.24.0")
		if err := CheckGoAndDprintVersions(root); err == nil {
			t.Fatal("expected error for dprint plugin mismatch, got nil")
		}
	})

	t.Run("rejects non-npm global dprint plugin", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, "1.27.3", "1.27.3", "go1.27", "0.25.2")
		path := filepath.Join(root, "config", "dprint", "dprint.jsonc")
		if err := os.WriteFile(path, []byte(`{"plugins":["npm:@dprint/json@0.25.2","https://plugins.dprint.dev/markdown-0.17.8.wasm"]}`), 0o644); err != nil {
			t.Fatalf("write global dprint.jsonc: %v", err)
		}
		if err := CheckGoAndDprintVersions(root); err == nil {
			t.Fatal("expected error for non-npm plugin in config/dprint/dprint.jsonc, got nil")
		}
	})

	t.Run("rejects unpinned npm global dprint plugin", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, "1.27.3", "1.27.3", "go1.27", "0.25.2")
		path := filepath.Join(root, "config", "dprint", "dprint.jsonc")
		if err := os.WriteFile(path, []byte(`{"plugins":["npm:@dprint/json@0.25.2","npm:@dprint/ruff"]}`), 0o644); err != nil {
			t.Fatalf("write global dprint.jsonc: %v", err)
		}
		if err := CheckGoAndDprintVersions(root); err == nil {
			t.Fatal("expected error for unpinned npm plugin in config/dprint/dprint.jsonc, got nil")
		}
	})

	t.Run("rejects stale dprint plugin hashes.json", func(t *testing.T) {
		root := t.TempDir()
		writeFiles(t, root, "1.27.3", "1.27.3", "go1.27", "0.25.2")
		path := filepath.Join(root, "pkgs", "by-name", "dp", "dprint-global-plugin-cache", "hashes.json")
		if err := os.WriteFile(path, []byte(`{"npm:@dprint/json@0.25.2":"sha256-AAA="}`), 0o644); err != nil {
			t.Fatalf("write hashes.json: %v", err)
		}
		if err := CheckGoAndDprintVersions(root); err == nil {
			t.Fatal("expected error for missing plugin in hashes.json, got nil")
		}
	})
}

func TestCheckByNamePrefixes(t *testing.T) {
	t.Run("valid layout", func(t *testing.T) {
		root := t.TempDir()
		for _, rel := range []string{
			"pkgs/by-name/gi/git-x/package.nix",
			"pkgs/by-name/p/p/package.nix",
		} {
			full := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", rel, err)
			}
			if err := os.WriteFile(full, []byte("{}"), 0o644); err != nil {
				t.Fatalf("write %s: %v", rel, err)
			}
		}
		if err := CheckByNamePrefixes(root); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("wrong prefix", func(t *testing.T) {
		root := t.TempDir()
		full := filepath.Join(root, "pkgs/by-name/xx/git-x/package.nix")
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte("{}"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
		if err := CheckByNamePrefixes(root); err == nil {
			t.Fatal("expected error for wrong by-name prefix, got nil")
		}
	})
}

func TestCheckZizmorIgnores(t *testing.T) {
	writeFile := func(t *testing.T, root, rel, content string) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	t.Run("allowed kachick workflows unpinned-uses", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, ".github/workflows/ci.yml",
			"jobs:\n  check:\n    uses: kachick/workflows/.github/workflows/reusable-ci.yml@main # zizmor: ignore[unpinned-uses]\n",
		)
		if err := CheckZizmorIgnores(root); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	disallowedCases := []struct {
		name    string
		rel     string
		content string
	}{
		{
			name:    "template-injection ignore",
			rel:     ".github/workflows/ci.yml",
			content: "steps:\n  - run: echo hi # zizmor: ignore[template-injection]\n",
		},
		{
			name:    "multiple rules on kachick workflows",
			rel:     ".github/workflows/ci.yml",
			content: "jobs:\n  check:\n    uses: kachick/workflows/.github/workflows/reusable-ci.yml@main # zizmor: ignore[unpinned-uses, template-injection]\n",
		},
		{
			name:    "unpinned-uses on other owner",
			rel:     ".github/workflows/ci.yml",
			content: "steps:\n  - uses: actions/checkout@v4 # zizmor: ignore[unpinned-uses]\n",
		},
		{
			name:    "unpinned-uses on non-workflows kachick repo",
			rel:     ".github/workflows/ci.yml",
			content: "jobs:\n  check:\n    uses: kachick/other/.github/workflows/ci.yml@main # zizmor: ignore[unpinned-uses]\n",
		},
		{
			name:    "standalone ignore comment line",
			rel:     ".github/workflows/ci.yml",
			content: "# zizmor: ignore[unpinned-uses]\njobs:\n  check:\n    uses: kachick/workflows/.github/workflows/reusable-ci.yml@main\n",
		},
		{
			name:    "ignore inside composite action",
			rel:     ".github/actions/my-action/action.yml",
			content: "runs:\n  steps:\n    - run: echo hi # zizmor: ignore[template-injection]\n",
		},
		{
			name:    "root zizmor config file",
			rel:     "zizmor.yml",
			content: "rules: {}\n",
		},
		{
			name:    "github zizmor config file",
			rel:     ".github/zizmor.yml",
			content: "rules: {}\n",
		},
	}

	for _, tc := range disallowedCases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, tc.rel, tc.content)
			if err := CheckZizmorIgnores(root); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestCheckBashHeaders(t *testing.T) {
	writeFile := func(t *testing.T, root, rel, content string) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	t.Run("valid bash files", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, "scripts/run.bash", "#!/usr/bin/env bash\n# shellcheck source=/dev/null\nsource /tmp/foo\n")
		writeFile(t, root, "home-manager/init.bash", "# shellcheck disable=SC2016\necho '$HOME'\n")
		if err := CheckBashHeaders(root); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	disallowedCases := []struct {
		name    string
		rel     string
		content string
	}{
		{
			name:    "shell=bash directive in non-script",
			rel:     "home-manager/init.bash",
			content: "# shellcheck shell=bash\necho hi\n",
		},
		{
			name:    "shell=bash combined with other directive in script",
			rel:     "scripts/run.bash",
			content: "#!/usr/bin/env bash\n# shellcheck disable=SC2016 shell=bash\necho '$HOME'\n",
		},
		{
			name:    "shebang outside scripts",
			rel:     "pkgs/by-name/fo/foo/foo.bash",
			content: "#!/usr/bin/env bash\necho hi\n",
		},
		{
			name:    "missing shebang in scripts",
			rel:     "scripts/run.bash",
			content: "echo hi\n",
		},
	}

	for _, tc := range disallowedCases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, tc.rel, tc.content)
			if err := CheckBashHeaders(root); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestCheckFlakeRenovateTracking(t *testing.T) {
	writeFile := func(t *testing.T, root, rel, content string) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	validRenovate := `{
  // comment
  "customManagers": [
    {
      "customType": "regex",
      "managerFilePatterns": ["/(^|/)flake\\.nix$/"],
      "matchStrings": [
        "\"github:(?<depName>[^/\"'?#]+/[^/\"'?#]+)/(?<currentValue>v?\\d+\\.\\d+\\.\\d+(?:-[0-9A-Za-z.-]+)?)[\"'?#]"
      ],
      "datasourceTemplate": "github-tags"
    }
  ]
}
`

	t.Run("matches semver tag inputs and ignores branches or channels", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, ".github/renovate.jsonc", validRenovate)
		writeFile(t, root, "flake.nix", `{
  inputs = {
    nixpkgs.url = "https://channels.nixos.org/nixos-unstable/nixexprs.tar.zst";
    kanata-tray.url = "github:kachick/kanata-tray/cgo-disabled";
    iets.url = "github:numtide/iets/v0.2.0";
    sub.url = "github:org/repo/1.2.3-rc.1?dir=nix";
  };
}
`)
		if err := CheckFlakeRenovateTracking(root); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("rejects uncovered tag-pinned flake input", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, ".github/renovate.jsonc", validRenovate)
		writeFile(t, root, "flake.nix", `{
  inputs = {
    short-tag.url = "github:org/repo/v1.2";
  };
}
`)
		if err := CheckFlakeRenovateTracking(root); err == nil {
			t.Fatal("expected error for uncovered tag-pinned input, got nil")
		}
	})

	t.Run("rejects uncovered tarball tag URL", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, ".github/renovate.jsonc", validRenovate)
		writeFile(t, root, "flake.nix", `{
  inputs = {
    tarball.url = "https://github.com/org/repo/archive/refs/tags/v1.0.0.tar.gz";
  };
}
`)
		if err := CheckFlakeRenovateTracking(root); err == nil {
			t.Fatal("expected error for uncovered tarball tag URL, got nil")
		}
	})

	t.Run("rejects non-RE2 regex in renovate config", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, ".github/renovate.jsonc", `{
  "customManagers": [
    {
      "customType": "regex",
      "managerFilePatterns": ["/(^|/)flake\\.nix$/"],
      "matchStrings": [
        "\"github:(?<depName>[^/]+/[^/]+)/(?<currentValue>v\\d+\\.\\d+\\.\\d+)(?=\")"
      ]
    }
  ]
}
`)
		writeFile(t, root, "flake.nix", `{ inputs.iets.url = "github:numtide/iets/v0.2.0"; }`)
		if err := CheckFlakeRenovateTracking(root); err == nil {
			t.Fatal("expected error for non-RE2 lookahead regex, got nil")
		}
	})

	t.Run("handles multiline input URLs and ignores comments or outputs", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, ".github/renovate.jsonc", validRenovate)
		writeFile(t, root, "flake.nix", `{
  inputs = {
    /* block comment: url = "github:org/repo/v1.0" */
    iets = {
      url =
        "github:numtide/iets/v0.3.0";
    };
  };
  outputs = { ... }: {
    # Not an input URL; AST traversal must ignore outputs.
    meta.url = "github:org/repo/v1.0";
  };
}
`)
		if err := CheckFlakeRenovateTracking(root); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("catches multiline uncovered tag-pinned input URL", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, ".github/renovate.jsonc", validRenovate)
		writeFile(t, root, "flake.nix", `{
  inputs = {
    short-tag = {
      url =
        "github:org/repo/v1.2";
    };
  };
}
`)
		if err := CheckFlakeRenovateTracking(root); err == nil {
			t.Fatal("expected error for multiline uncovered tag-pinned input, got nil")
		}
	})
}

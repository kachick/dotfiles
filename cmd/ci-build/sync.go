package main

import (
	"encoding/json/v2"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type PackageConfig struct {
	Build  bool   `json:"build"`
	Test   bool   `json:"test"`
	Update bool   `json:"update"`
	Unfree bool   `json:"unfree,omitempty"`
	MinAge string `json:"minAge,omitempty"`
	Note   string `json:"note,omitempty"`
}

type PackagesFile struct {
	Packages map[string]PackageConfig `json:"packages"`
}

const (
	beginMarker = "# BEGIN MANAGED PACKAGES"
	endMarker   = "# END MANAGED PACKAGES"
)

func runSyncWorkflows(args []string) error {
	fs := flag.NewFlagSet("sync-workflows", flag.ContinueOnError)
	checkOnly := fs.Bool("check", false, "Fail if workflows are out of sync without modifying files")
	if err := fs.Parse(args); err != nil {
		return err
	}

	repoRootBytes, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return fmt.Errorf("failed to detect repository root: %w", err)
	}
	repoRoot := strings.TrimSpace(string(repoRootBytes))

	packagesPath := filepath.Join(repoRoot, "pkgs", "list.json")
	packagesFile, err := loadPackagesConfig(packagesPath)
	if err != nil {
		return fmt.Errorf("loading pkgs/list.json: %w", err)
	}

	// 1. Generate nix.yml (free) and unfree.yml (unfree) parallel steps
	sortedNames := make([]string, 0, len(packagesFile.Packages))
	for name := range packagesFile.Packages {
		sortedNames = append(sortedNames, name)
	}
	sort.Strings(sortedNames)

	var packageLinuxEntries []string
	var unfreePackageEntries []string
	for _, name := range sortedNames {
		cfg := packagesFile.Packages[name]
		if !cfg.Build {
			continue
		}
		cmd := fmt.Sprintf("go run ./cmd/ci-build package %s", name)
		if !cfg.Test {
			cmd += " --skip-tests"
		}
		entry := fmt.Sprintf("          - name: %s\n            run: %s", name, cmd)
		if cfg.Unfree {
			unfreePackageEntries = append(unfreePackageEntries, entry)
		} else {
			packageLinuxEntries = append(packageLinuxEntries, entry)
		}
	}
	packageLinuxBlock := strings.Join(packageLinuxEntries, "\n\n")
	unfreePackageBlock := strings.Join(unfreePackageEntries, "\n\n")

	// 2. Generate update-local-packages.yml matrix entries
	var updateEntries []string
	for _, name := range sortedNames {
		cfg := packagesFile.Packages[name]
		if !cfg.Update {
			continue
		}
		updateEntries = append(updateEntries, fmt.Sprintf("          - %s", name))
	}
	updateBlock := strings.Join(updateEntries, "\n")

	targets := []struct {
		relPath string
		content string
	}{
		{relPath: ".github/workflows/nix.yml", content: packageLinuxBlock},
		{relPath: ".github/workflows/unfree.yml", content: unfreePackageBlock},
		{relPath: ".github/workflows/update-local-packages.yml", content: updateBlock},
	}

	hasDiff := false
	for _, target := range targets {
		fullPath := filepath.Join(repoRoot, target.relPath)
		origBytes, err := os.ReadFile(fullPath)
		if err != nil {
			return fmt.Errorf("reading %s: %w", target.relPath, err)
		}
		orig := string(origBytes)

		updated, err := replaceMarkedBlock(orig, target.content)
		if err != nil {
			return fmt.Errorf("updating %s: %w", target.relPath, err)
		}

		if orig != updated {
			hasDiff = true
			if *checkOnly {
				fmt.Fprintf(os.Stderr, "%s is out of sync with pkgs/list.json\n", target.relPath)
			} else {
				if err := os.WriteFile(fullPath, []byte(updated), 0o644); err != nil {
					return fmt.Errorf("writing %s: %w", target.relPath, err)
				}
				fmt.Printf("Updated %s\n", target.relPath)
			}
		}
	}

	if *checkOnly && hasDiff {
		return fmt.Errorf("workflows are not synchronized with pkgs/list.json. Run 'go run ./cmd/ci-build sync-workflows' to update them")
	}

	if !hasDiff {
		fmt.Println("All workflows are up to date.")
	}

	return nil
}

func loadPackagesConfig(path string) (*PackagesFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}

	var pf PackagesFile
	if err := json.Unmarshal(data, &pf, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("unmarshaling JSON from %s: %w", path, err)
	}
	for name, cfg := range pf.Packages {
		switch cfg.MinAge {
		case "":
		case "none":
			if !cfg.Update {
				return nil, fmt.Errorf("%s: minAge %q is only valid when update is true", name, cfg.MinAge)
			}
			if cfg.Unfree {
				return nil, fmt.Errorf("%s: unfree packages already skip minAge; remove redundant minAge %q", name, cfg.MinAge)
			}
			if strings.TrimSpace(cfg.Note) == "" {
				return nil, fmt.Errorf("%s: minAge %q requires a non-empty note explaining why", name, cfg.MinAge)
			}
		default:
			return nil, fmt.Errorf("%s: unsupported minAge %q (only \"none\" is allowed)", name, cfg.MinAge)
		}
	}
	return &pf, nil
}

func replaceMarkedBlock(content, newBlock string) (string, error) {
	beginIdx := strings.Index(content, beginMarker)
	if beginIdx == -1 {
		return "", fmt.Errorf("marker %q not found", beginMarker)
	}
	endIdx := strings.Index(content, endMarker)
	if endIdx == -1 {
		return "", fmt.Errorf("marker %q not found", endMarker)
	}
	if beginIdx >= endIdx {
		return "", fmt.Errorf("invalid marker positions: begin %d, end %d", beginIdx, endIdx)
	}

	// Find the end of the line containing beginMarker
	beginLineEnd := strings.Index(content[beginIdx:], "\n")
	if beginLineEnd == -1 {
		return "", fmt.Errorf("malformed line after begin marker")
	}
	beginLineEnd += beginIdx + 1

	// Find the start of the line containing endMarker
	endLineStart := strings.LastIndex(content[:endIdx], "\n")
	if endLineStart == -1 {
		endLineStart = 0
	} else {
		endLineStart += 1
	}

	var sb strings.Builder
	sb.WriteString(content[:beginLineEnd])
	sb.WriteString(newBlock)
	sb.WriteString("\n")
	sb.WriteString(content[endLineStart:])

	return sb.String(), nil
}

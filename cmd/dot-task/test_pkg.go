package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func runTestPkg(args []string, e env) error {
	fs := flag.NewFlagSet("test-pkg", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listFlag := fs.Bool("list", false, "list local Go packages under pkgs/by-name")

	// Stop parsing flags at the first positional package name so trailing
	// arguments (such as -v or -run) pass through to `go test`.
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(e.stdout, "Usage: dot-task test-pkg [--list] <package> [go test args...]\n")
			return nil
		}
		return fmt.Errorf("usage: dot-task test-pkg [--list] <package> [go test args...]")
	}

	root, err := e.getwd()
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}

	if *listFlag {
		pkgs, err := discoverLocalGoPackages(root)
		if err != nil {
			return err
		}
		for _, name := range pkgs {
			fmt.Fprintln(e.stdout, name)
		}
		return nil
	}

	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: dot-task test-pkg [--list] <package> [go test args...]")
	}

	pkgName := pos[0]
	extraGoTestArgs := pos[1:]

	relDir, err := resolveLocalGoPackageDir(root, pkgName)
	if err != nil {
		return err
	}

	devTarget := ".#" + pkgName
	integrationTarget := devTarget + ".passthru.tests.integration"
	hasIntegrationDrv, err := e.cmdExitOK("nix", "eval", "--no-update-lock-file", integrationTarget+".drvPath")
	if err != nil {
		return fmt.Errorf("check %s: %w", integrationTarget, err)
	}
	if hasIntegrationDrv {
		devTarget = integrationTarget
	}

	goArgs := []string{
		"develop",
		"--no-update-lock-file",
		devTarget,
		"--command",
		"go",
		"test",
		"-tags=integration",
		"./" + filepath.ToSlash(relDir) + "/...",
	}
	goArgs = append(goArgs, extraGoTestArgs...)
	return e.runCmd("nix", goArgs...)
}

func resolveLocalGoPackageDir(root, pkgName string) (string, error) {
	if pkgName == "" || strings.ContainsAny(pkgName, "/\\") || pkgName == "." || pkgName == ".." {
		return "", fmt.Errorf("invalid package name %q", pkgName)
	}
	prefix := pkgName
	if len(prefix) > 2 {
		prefix = prefix[:2]
	}
	rel := filepath.Join("pkgs", "by-name", prefix, pkgName)
	full := filepath.Join(root, rel)
	info, err := os.Stat(full)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("package directory not found: %s", rel)
	}
	hasGo, err := dirHasGoFiles(full)
	if err != nil {
		return "", err
	}
	if !hasGo {
		return "", fmt.Errorf("package %q has no Go source files under %s", pkgName, rel)
	}
	return rel, nil
}

func discoverLocalGoPackages(root string) ([]string, error) {
	byNameDir := filepath.Join(root, "pkgs", "by-name")
	prefixes, err := os.ReadDir(byNameDir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", byNameDir, err)
	}
	var names []string
	for _, prefixEntry := range prefixes {
		if !prefixEntry.IsDir() {
			continue
		}
		pkgs, err := os.ReadDir(filepath.Join(byNameDir, prefixEntry.Name()))
		if err != nil {
			return nil, err
		}
		for _, pkgEntry := range pkgs {
			if !pkgEntry.IsDir() {
				continue
			}
			full := filepath.Join(byNameDir, prefixEntry.Name(), pkgEntry.Name())
			hasGo, err := dirHasGoFiles(full)
			if err != nil {
				return nil, err
			}
			if hasGo {
				names = append(names, pkgEntry.Name())
			}
		}
	}
	sort.Strings(names)
	return names, nil
}

func dirHasGoFiles(dir string) (bool, error) {
	found := false
	err := filepath.WalkDir(dir, func(_ string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".go") {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found, err
}

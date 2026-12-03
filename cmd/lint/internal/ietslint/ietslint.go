package ietslint

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Evaluate all flake derivation outputs in pure mode without writing .drv files.
const flakeSelectExpr = `f: {
  checks = f.checks;
  devShells = f.devShells;
  formatter = f.formatter;
  packages = f.packages;
  homeConfigurations = builtins.mapAttrs (_: c: c.activationPackage) f.homeConfigurations;
  nixosConfigurations = builtins.mapAttrs (_: c: c.config.system.build.toplevel) f.nixosConfigurations;
}`

type evalJob struct {
	Attr  string `json:"attr"`
	Error string `json:"error"`
}

// Run evaluates all flake outputs with `iets eval-jobs` so evaluator lints in
// `iets.toml` run against every check, devShell, formatter, package, Home Manager
// config, and NixOS config.
func Run(root string) (int, error) {
	cmd := exec.Command(
		"iets",
		"eval-jobs",
		"--no-instantiate",
		"--flake", ".",
		"--force-recurse",
		"--select", flakeSelectExpr,
	)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "IETS_PROGRESS=false")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	count, parseErr := parseEvalJobsOutput(stdout.Bytes(), stderr.Bytes())
	if runErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return count, errors.Join(fmt.Errorf("iets eval-jobs failed: %w\n%s", runErr, msg), parseErr)
		}
		return count, errors.Join(fmt.Errorf("iets eval-jobs failed: %w", runErr), parseErr)
	}
	return count, parseErr
}

func parseEvalJobsOutput(stdout, stderr []byte) (int, error) {
	var errs []error

	// Fail closed on warnings (such as unknown-lint typos in iets.toml).
	stderrScanner := bufio.NewScanner(bytes.NewReader(stderr))
	for stderrScanner.Scan() {
		line := strings.TrimSpace(stderrScanner.Text())
		if strings.HasPrefix(line, "warning:") {
			errs = append(errs, fmt.Errorf("iets eval-jobs warning: %s", line))
		}
	}
	if err := stderrScanner.Err(); err != nil {
		errs = append(errs, fmt.Errorf("reading iets stderr: %w", err))
	}

	jobCount := 0
	stdoutScanner := bufio.NewScanner(bytes.NewReader(stdout))
	// Raise the default 64 KiB token limit because error traces can be long.
	stdoutScanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for stdoutScanner.Scan() {
		line := bytes.TrimSpace(stdoutScanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var job evalJob
		if err := json.Unmarshal(line, &job); err != nil {
			errs = append(errs, fmt.Errorf("parsing iets eval-jobs output line %q: %w", string(line), err))
			continue
		}
		jobCount++
		if job.Error != "" {
			errs = append(errs, fmt.Errorf("iets lint failed for %s:\n%s", job.Attr, job.Error))
		}
	}
	if err := stdoutScanner.Err(); err != nil {
		errs = append(errs, fmt.Errorf("reading iets stdout: %w", err))
	}

	if jobCount == 0 && len(errs) == 0 {
		errs = append(errs, errors.New("iets eval-jobs evaluated 0 jobs"))
	}

	return jobCount, errors.Join(errs...)
}

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	defaultWarmup  = "3"
	defaultRuns    = "10"
	defaultTimeout = 10 * time.Second
	defaultPTYRows = 24
	defaultPTYCols = 80
)

var (
	ansiPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[78=><]`)
	dsrQuery    = []byte("\x1b[6n")
	dsrResponse = []byte("\x1b[1;1R")
)

type benchCase struct {
	name      string
	cmd       []string
	coldCache bool
}

type shellSpec struct {
	name           string
	interactiveCmd []string
	noRCCmd        []string
}

func defaultBenchCases(includeAll bool) []benchCase {
	shells := []shellSpec{
		{
			name:           "zsh",
			interactiveCmd: []string{"zsh", "--interactive"},
			noRCCmd:        []string{"zsh", "--no-rcs", "--interactive"},
		},
		{
			name:           "bash",
			interactiveCmd: []string{"bash", "-i"},
			noRCCmd:        []string{"bash", "--norc", "-i"},
		},
		{
			name:           "brush",
			interactiveCmd: []string{"brush", "-i"},
			noRCCmd:        []string{"brush", "--norc", "--no-config", "-i"},
		},
		{
			name:           "nu",
			interactiveCmd: []string{"nu", "--interactive"},
			noRCCmd:        []string{"nu", "--no-config-file", "--interactive"},
		},
	}

	capacity := len(shells)
	if includeAll {
		capacity *= 3
	}
	cases := make([]benchCase, 0, capacity)
	for _, s := range shells {
		cases = append(cases, benchCase{
			name: s.name + " (interactive, cached)",
			cmd:  s.interactiveCmd,
		})
		if includeAll {
			cases = append(cases,
				benchCase{
					name:      s.name + " (interactive, cold-cache)",
					cmd:       s.interactiveCmd,
					coldCache: true,
				},
				benchCase{
					name: s.name + " (no-rc)",
					cmd:  s.noRCCmd,
				},
			)
		}
	}
	return cases
}

func parseRunnerArgs(args []string) (bool, []string) {
	includeAll := false
	hyperfineArgs := make([]string, 0, len(args))
	for i, arg := range args {
		if arg == "--" {
			hyperfineArgs = append(hyperfineArgs, args[i:]...)
			break
		}
		if arg == "--all" {
			includeAll = true
			continue
		}
		hyperfineArgs = append(hyperfineArgs, arg)
	}
	return includeAll, hyperfineArgs
}

func shellQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

func formatProbeCommand(selfPath string, c benchCase) string {
	parts := make([]string, 0, len(c.cmd)+4)
	parts = append(parts, shellQuote(selfPath), "--probe")
	if c.coldCache {
		parts = append(parts, "--cold-cache")
	}
	parts = append(parts, "--")
	for _, arg := range c.cmd {
		parts = append(parts, shellQuote(arg))
	}
	return strings.Join(parts, " ")
}

func hasFlag(args []string, names ...string) bool {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		for _, name := range names {
			if arg == name || strings.HasPrefix(arg, name+"=") {
				return true
			}
		}
	}
	return false
}

func buildHyperfineArgs(selfPath string, userArgs []string, cases []benchCase) []string {
	args := make([]string, 0, len(userArgs)+len(cases)*3+6)

	if !hasFlag(userArgs, "--warmup", "-w") {
		args = append(args, "--warmup", defaultWarmup)
	}
	if !hasFlag(userArgs, "--runs", "-r", "--min-runs", "-m", "--max-runs", "-M") {
		args = append(args, "--runs", defaultRuns)
	}
	if !hasFlag(userArgs, "--shell", "-S", "-N") {
		args = append(args, "--shell", "none")
	}

	args = append(args, userArgs...)

	for _, c := range cases {
		args = append(args, "--command-name", c.name, formatProbeCommand(selfPath, c))
	}
	return args
}

func prepareProbeEnv(baseEnv []string, cacheDir string) []string {
	envMap := make(map[string]string, len(baseEnv)+5)
	order := make([]string, 0, len(baseEnv)+5)

	for _, entry := range baseEnv {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if _, exists := envMap[k]; !exists {
			order = append(order, k)
		}
		envMap[k] = v
	}

	// Avoid triggering bash->zsh delegation or reporting benchmark runs to herdr.
	delete(envMap, "ZELLIJ")
	delete(envMap, "HERDR_ENV")
	delete(envMap, "HERDR_WORKSPACE_ID")

	if term := envMap["TERM"]; term == "" || term == "dumb" {
		if _, exists := envMap["TERM"]; !exists {
			order = append(order, "TERM")
		}
		envMap["TERM"] = "xterm-256color"
	}

	// Keep SHLVL >= 2 so delegate_to_zsh does not replace bash with zsh.
	if shlvl := envMap["SHLVL"]; shlvl == "" || shlvl == "1" {
		if _, exists := envMap["SHLVL"]; !exists {
			order = append(order, "SHLVL")
		}
		envMap["SHLVL"] = "2"
	}

	// Suppress zsh's PROMPT_SP end-of-line '%' marker so it cannot trigger prompt detection early.
	if _, exists := envMap["PROMPT_EOL_MARK"]; !exists {
		order = append(order, "PROMPT_EOL_MARK")
	}
	envMap["PROMPT_EOL_MARK"] = ""

	if cacheDir != "" {
		if _, exists := envMap["XDG_CACHE_HOME"]; !exists {
			order = append(order, "XDG_CACHE_HOME")
		}
		envMap["XDG_CACHE_HOME"] = cacheDir
	}

	out := make([]string, 0, len(envMap))
	for _, k := range order {
		if v, ok := envMap[k]; ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func hasPrompt(raw []byte) bool {
	plain := ansiPattern.ReplaceAll(raw, nil)
	if idx := bytes.LastIndexByte(plain, '\n'); idx >= 0 {
		plain = plain[idx+1:]
	}
	if idx := bytes.LastIndexByte(plain, '\r'); idx >= 0 {
		plain = plain[idx+1:]
	}
	plain = bytes.TrimRight(plain, " \t")
	if len(plain) == 0 {
		return false
	}
	switch plain[len(plain)-1] {
	case '>', '$', '%', '#':
		return true
	default:
		return false
	}
}

func probeShell(shellCmd []string, timeout time.Duration, coldCache bool) error {
	if len(shellCmd) == 0 {
		return errors.New("missing shell command after --probe")
	}

	var cacheDir string
	if coldCache {
		var err error
		cacheDir, err = os.MkdirTemp("", "bench-shells-cache-*")
		if err != nil {
			return fmt.Errorf("create temp cache dir: %w", err)
		}
		defer func() { _ = os.RemoveAll(cacheDir) }()
	}

	master, slave, err := openPTY(defaultPTYRows, defaultPTYCols)
	if err != nil {
		return err
	}
	defer func() { _ = master.Close() }()

	cmd := exec.Command(shellCmd[0], shellCmd[1:]...)
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.Env = prepareProbeEnv(os.Environ(), cacheDir)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}

	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		return fmt.Errorf("start %s: %w", shellCmd[0], err)
	}
	_ = slave.Close()

	// Kill the entire session/process group once prompt appears (or on timeout) so shutdown work
	// like saving large history files or running exit hooks is excluded from startup measurements.
	killGroup := func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}

	chunks := make(chan []byte, 16)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer close(chunks)
		var buf [4096]byte
		for {
			n, readErr := master.Read(buf[:])
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				chunks <- chunk
			}
			if readErr != nil {
				return
			}
		}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var acc []byte
	for {
		select {
		case chunk, ok := <-chunks:
			if !ok {
				waitErr := cmd.Wait()
				if waitErr != nil {
					return fmt.Errorf("%s exited before prompt: %w (output: %q)", shellCmd[0], waitErr, tailString(acc, 200))
				}
				return fmt.Errorf("%s exited before prompt (output: %q)", shellCmd[0], tailString(acc, 200))
			}
			if bytes.Contains(chunk, dsrQuery) {
				_, _ = master.Write(dsrResponse)
			}
			acc = append(acc, chunk...)
			if hasPrompt(acc) {
				killGroup()
				_ = master.Close()
				_ = cmd.Wait()
				<-readDone
				return nil
			}
		case <-timer.C:
			killGroup()
			_ = master.Close()
			_ = cmd.Wait()
			<-readDone
			return fmt.Errorf("timed out after %s waiting for %s prompt (output: %q)", timeout, shellCmd[0], tailString(acc, 200))
		}
	}
}

func tailString(b []byte, maxLen int) string {
	clean := ansiPattern.ReplaceAll(b, nil)
	if len(clean) > maxLen {
		clean = clean[len(clean)-maxLen:]
	}
	return string(clean)
}

func runProbeMode(args []string) int {
	fs := flag.NewFlagSet("bench_shells --probe", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	timeout := fs.Duration("timeout", defaultTimeout, "timeout waiting for the first prompt")
	coldCache := fs.Bool("cold-cache", false, "run with an empty temporary XDG_CACHE_HOME")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := probeShell(fs.Args(), *timeout, *coldCache); err != nil {
		fmt.Fprintf(os.Stderr, "bench_shells: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  bench_shells [--all] [hyperfine options...]")
	fmt.Fprintln(w, "  bench_shells --probe [--timeout 10s] [--cold-cache] -- <shell> [args...]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Options:")
	fmt.Fprintln(w, "  --all         include cold-cache and no-rc cases for all shells")
	fmt.Fprintln(w, "  --cold-cache  run probe with an empty temporary XDG_CACHE_HOME")
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "--probe":
			os.Exit(runProbeMode(args[1:]))
		case "--help":
			printUsage(os.Stdout)
			return
		}
	}

	selfPath, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "bench_shells: resolve executable: %v\n", err)
		os.Exit(1)
	}

	includeAll, hyperfineArgs := parseRunnerArgs(args)
	hfArgs := buildHyperfineArgs(selfPath, hyperfineArgs, defaultBenchCases(includeAll))
	cmd := exec.Command("hyperfine", hfArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "bench_shells: %v\n", err)
		os.Exit(1)
	}
}

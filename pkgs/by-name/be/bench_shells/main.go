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
	name string
	cmd  []string
}

func defaultBenchCases() []benchCase {
	return []benchCase{
		{name: "zsh (interactive)", cmd: []string{"zsh", "--interactive"}},
		{name: "zsh (no-rc)", cmd: []string{"zsh", "--no-rcs", "--interactive"}},
		{name: "bash (interactive)", cmd: []string{"bash", "-i"}},
		{name: "bash (no-rc)", cmd: []string{"bash", "--norc", "-i"}},
		{name: "brush (interactive)", cmd: []string{"brush", "-i"}},
		{name: "brush (no-rc)", cmd: []string{"brush", "--norc", "--no-config", "-i"}},
		{name: "nu (interactive)", cmd: []string{"nu", "--interactive"}},
		{name: "nu (no-rc)", cmd: []string{"nu", "--no-config-file", "--interactive"}},
	}
}

func shellQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

func formatProbeCommand(selfPath string, shellCmd []string) string {
	parts := make([]string, 0, len(shellCmd)+3)
	parts = append(parts, shellQuote(selfPath), "--probe", "--")
	for _, arg := range shellCmd {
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
		args = append(args, "--command-name", c.name, formatProbeCommand(selfPath, c.cmd))
	}
	return args
}

func prepareProbeEnv(baseEnv []string) []string {
	envMap := make(map[string]string, len(baseEnv)+4)
	order := make([]string, 0, len(baseEnv)+4)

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

func probeShell(shellCmd []string, timeout time.Duration) error {
	if len(shellCmd) == 0 {
		return errors.New("missing shell command after --probe")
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
	cmd.Env = prepareProbeEnv(os.Environ())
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
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := probeShell(fs.Args(), *timeout); err != nil {
		fmt.Fprintf(os.Stderr, "bench_shells: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  bench_shells [hyperfine options...]")
	fmt.Fprintln(w, "  bench_shells --probe [--timeout 10s] -- <shell> [args...]")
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

	hfArgs := buildHyperfineArgs(selfPath, args, defaultBenchCases())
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

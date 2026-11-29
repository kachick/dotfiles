package runner

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type Cmd struct {
	Name string
	Path string
	Args []string
}

func (c Cmd) Label() string {
	if c.Name != "" {
		return c.Name
	}
	return c.Path
}

type Commands []Cmd

type Result struct {
	Cmd      Cmd
	Output   []byte
	Duration time.Duration
	Err      error
}

type ParallelOptions struct {
	// Stream receives live "[label] line" output while commands run.
	// When nil, output is buffered and printed via log.Printf after completion.
	Stream io.Writer
	// Summary receives the pass/fail table and failed command logs after all commands finish.
	// Defaults to Stream when Stream is non-nil.
	Summary io.Writer
	// StepSummaryPath appends a Markdown summary when set (e.g. $GITHUB_STEP_SUMMARY).
	StepSummaryPath string
	// Title is used as the heading in the summary output.
	Title string
}

// Why not external display-width libraries:
// Command arguments logged here are file paths and flags where character count is enough,
// avoiding external Unicode table dependencies in go.mod.
func truncateArgs(args []string) string {
	s := strings.Join(args, " ")
	runes := []rune(s)
	if len(runes) <= 60 {
		return s
	}
	return string(runes[:57]) + "..."
}

func (cmds Commands) ParallelRun() error {
	return cmds.ParallelRunWithOptions(ParallelOptions{})
}

func (cmds Commands) ParallelRunWithOptions(opts ParallelOptions) error {
	results := make([]Result, len(cmds))
	var streamMu sync.Mutex

	var wg sync.WaitGroup
	for i, cmd := range cmds {
		wg.Go(func() {
			start := time.Now()
			if opts.Stream == nil {
				output, err := exec.Command(cmd.Path, cmd.Args...).CombinedOutput()
				results[i] = Result{
					Cmd:      cmd,
					Output:   output,
					Duration: time.Since(start),
					Err:      err,
				}
				return
			}

			pw := newLinePrefixWriter(cmd.Label(), opts.Stream, &streamMu)
			execCmd := exec.Command(cmd.Path, cmd.Args...)
			execCmd.Stdout = pw
			execCmd.Stderr = pw
			err := execCmd.Run()
			pw.Flush()
			results[i] = Result{
				Cmd:      cmd,
				Output:   pw.Bytes(),
				Duration: time.Since(start),
				Err:      err,
			}
		})
	}
	wg.Wait()

	var errs []error
	if opts.Stream == nil {
		for _, res := range results {
			log.Printf("%s %s\n%s\n", res.Cmd.Path, truncateArgs(res.Cmd.Args), string(res.Output))
			if res.Err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", res.Cmd.Label(), res.Err))
			}
		}
		return errors.Join(errs...)
	}

	summaryOut := opts.Summary
	if summaryOut == nil {
		summaryOut = opts.Stream
	}
	writeTextSummary(summaryOut, opts.Title, results)

	if opts.StepSummaryPath != "" {
		if err := appendStepSummary(opts.StepSummaryPath, opts.Title, results); err != nil {
			fmt.Fprintf(summaryOut, "Warning: failed to write step summary: %v\n", err)
		}
	}

	for _, res := range results {
		if res.Err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", res.Cmd.Label(), res.Err))
		}
	}
	return errors.Join(errs...)
}

func (cmds Commands) SequentialRun() error {
	for _, cmd := range cmds {
		output, err := exec.Command(cmd.Path, cmd.Args...).CombinedOutput()
		log.Printf("%s %s\n%s\n", cmd.Path, truncateArgs(cmd.Args), string(output))
		if err != nil {
			return fmt.Errorf("%s: %w", cmd.Label(), err)
		}
	}
	return nil
}

type linePrefixWriter struct {
	prefix   string
	stream   io.Writer
	streamMu *sync.Mutex

	mu      sync.Mutex
	all     bytes.Buffer
	pending []byte
}

func newLinePrefixWriter(label string, stream io.Writer, streamMu *sync.Mutex) *linePrefixWriter {
	return &linePrefixWriter{
		prefix:   "[" + label + "] ",
		stream:   stream,
		streamMu: streamMu,
	}
}

func (w *linePrefixWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.all.Write(p)
	w.pending = append(w.pending, p...)

	for {
		idx := bytes.IndexByte(w.pending, '\n')
		if idx < 0 {
			break
		}
		line := w.pending[:idx+1]
		w.emitLine(line)
		w.pending = w.pending[idx+1:]
	}
	return len(p), nil
}

func (w *linePrefixWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()

	if len(w.pending) > 0 {
		line := append(w.pending, '\n')
		w.emitLine(line)
		w.pending = nil
	}
}

func (w *linePrefixWriter) Bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return bytes.Clone(w.all.Bytes())
}

func (w *linePrefixWriter) emitLine(line []byte) {
	w.streamMu.Lock()
	defer w.streamMu.Unlock()
	_, _ = io.WriteString(w.stream, w.prefix)
	_, _ = w.stream.Write(line)
}

func writeTextSummary(w io.Writer, title string, results []Result) {
	if title == "" {
		title = "summary"
	} else {
		title += " summary"
	}
	fmt.Fprintf(w, "\n=== %s ===\n", title)
	for _, res := range results {
		status := "PASS"
		if res.Err != nil {
			status = "FAIL"
		}
		fmt.Fprintf(w, "  %s  %-24s (%s)\n", status, res.Cmd.Label(), formatDuration(res.Duration))
	}

	for _, res := range results {
		if res.Err == nil {
			continue
		}
		fmt.Fprintf(w, "\n--- FAIL: %s ---\n", res.Cmd.Label())
		out := bytes.TrimRight(res.Output, "\n")
		if len(out) > 0 {
			_, _ = w.Write(out)
			_, _ = io.WriteString(w, "\n")
		}
	}
}

func appendStepSummary(path, title string, results []Result) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	if title == "" {
		title = "Checks"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### %s\n\n", title)
	b.WriteString("| Task | Status | Duration |\n")
	b.WriteString("| --- | --- | --- |\n")
	for _, res := range results {
		status := "PASS"
		if res.Err != nil {
			status = "FAIL"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", res.Cmd.Label(), status, formatDuration(res.Duration))
	}

	for _, res := range results {
		if res.Err == nil {
			continue
		}
		fmt.Fprintf(&b, "\n<details open>\n<summary>FAIL: %s</summary>\n\n", res.Cmd.Label())
		out := strings.TrimRight(string(res.Output), "\n")
		// Use a fence longer than any backtick sequence in output so logs cannot break Markdown.
		fence := "```"
		for strings.Contains(out, fence) {
			fence += "`"
		}
		fmt.Fprintf(&b, "%stext\n%s\n%s\n</details>\n", fence, out, fence)
	}
	b.WriteString("\n")

	_, err = io.WriteString(f, b.String())
	return err
}

func formatDuration(d time.Duration) string {
	return fmt.Sprintf("%.1fs", d.Seconds())
}

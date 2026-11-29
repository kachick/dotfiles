package runner

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParallelRunCollectsAllErrors(t *testing.T) {
	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)

	cmds := Commands{
		{Path: "sh", Args: []string{"-c", "echo fail-one; exit 1"}},
		{Path: "sh", Args: []string{"-c", "echo ok-two"}},
		{Path: "sh", Args: []string{"-c", "echo fail-three; exit 2"}},
	}

	err := cmds.ParallelRun()
	if err == nil {
		t.Fatal("expected error from ParallelRun, got nil")
	}

	logged := buf.String()
	for _, want := range []string{"fail-one", "ok-two", "fail-three"} {
		if !strings.Contains(logged, want) {
			t.Errorf("expected log output to contain %q, got:\n%s", want, logged)
		}
	}
}

func TestParallelRunWithOptionsStreamsAndSummarizes(t *testing.T) {
	var streamBuf bytes.Buffer
	var summaryBuf bytes.Buffer
	stepSummaryPath := filepath.Join(t.TempDir(), "step-summary.md")

	cmds := Commands{
		{Name: "alpha", Path: "sh", Args: []string{"-c", "echo alpha-ok"}},
		{Name: "beta", Path: "sh", Args: []string{"-c", "echo beta-boom >&2; exit 1"}},
	}

	err := cmds.ParallelRunWithOptions(ParallelOptions{
		Stream:          &streamBuf,
		Summary:         &summaryBuf,
		StepSummaryPath: stepSummaryPath,
		Title:           "ci-dev",
	})
	if err == nil {
		t.Fatal("expected error when a command fails, got nil")
	}

	streamed := streamBuf.String()
	for _, want := range []string{"[alpha] alpha-ok", "[beta] beta-boom"} {
		if !strings.Contains(streamed, want) {
			t.Errorf("expected streamed output to contain %q, got:\n%s", want, streamed)
		}
	}

	summary := summaryBuf.String()
	for _, want := range []string{"=== ci-dev summary ===", "PASS  alpha", "FAIL  beta", "--- FAIL: beta ---", "beta-boom"} {
		if !strings.Contains(summary, want) {
			t.Errorf("expected summary to contain %q, got:\n%s", want, summary)
		}
	}
	if strings.Contains(summary, "--- FAIL: alpha ---") {
		t.Errorf("did not expect passing task in failed log section:\n%s", summary)
	}

	stepSummaryBytes, readErr := os.ReadFile(stepSummaryPath)
	if readErr != nil {
		t.Fatalf("reading step summary: %v", readErr)
	}
	stepSummary := string(stepSummaryBytes)
	for _, want := range []string{"### ci-dev", "| `alpha` | PASS |", "| `beta` | FAIL |", "<summary>FAIL: beta</summary>", "beta-boom"} {
		if !strings.Contains(stepSummary, want) {
			t.Errorf("expected step summary to contain %q, got:\n%s", want, stepSummary)
		}
	}
}

func TestSequentialRunStopsOnFirstError(t *testing.T) {
	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)

	cmds := Commands{
		{Path: "sh", Args: []string{"-c", "echo step-one; exit 1"}},
		{Path: "sh", Args: []string{"-c", "echo step-two"}},
	}

	err := cmds.SequentialRun()
	if err == nil {
		t.Fatal("expected error from SequentialRun, got nil")
	}

	logged := buf.String()
	if !strings.Contains(logged, "step-one") {
		t.Errorf("expected log output to contain step-one, got:\n%s", logged)
	}
	if strings.Contains(logged, "step-two") {
		t.Errorf("expected SequentialRun to stop before step-two, got:\n%s", logged)
	}
}

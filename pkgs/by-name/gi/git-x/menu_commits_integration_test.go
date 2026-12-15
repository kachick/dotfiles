//go:build integration

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRenderCmdPipelinePreservesWideSideBySideLine(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := renderCmdPipeline(helperPipeCommand(t, "emit-wide-side-by-side"), 120, &stdout, &stderr); err != nil {
		t.Fatalf("renderCmdPipeline() failed: %v (stderr=%q)", err, stderr.String())
	}

	gotLines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(gotLines) != 1 {
		t.Fatalf("renderCmdPipeline() wrapped a 120-column side-by-side line into %d lines:\n%s", len(gotLines), stdout.String())
	}
}

func TestRenderCmdPipelinePropagatesProducerError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := renderCmdPipeline(helperPipeCommand(t, "consumer-fail"), 120, &stdout, &stderr)
	if err == nil {
		t.Fatalf("renderCmdPipeline() = nil, want producer exit error")
	}
}

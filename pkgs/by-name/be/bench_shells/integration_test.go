//go:build integration

package main

import (
	"os"
	"testing"
	"time"
)

func TestProbeShellPTY(t *testing.T) {
	if _, err := os.Stat("/dev/ptmx"); err != nil {
		t.Skipf("/dev/ptmx unavailable: %v", err)
	}

	if err := probeShell([]string{"bash", "--norc", "--noprofile", "-i"}, 5*time.Second, false); err != nil {
		t.Fatalf("probeShell(bash) failed: %v", err)
	}

	if err := probeShell([]string{"bash", "--norc", "--noprofile", "-i"}, 5*time.Second, true); err != nil {
		t.Fatalf("probeShell(bash, coldCache) failed: %v", err)
	}

	if err := probeShell([]string{"bash", "--norc", "--noprofile", "-c", "exit 1"}, 5*time.Second, false); err == nil {
		t.Fatal("probeShell should fail when shell exits before printing a prompt")
	}
}

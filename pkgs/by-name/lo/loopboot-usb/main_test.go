package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunCLISubcommands(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"help"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("help returned %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "loopboot-usb") {
		t.Fatalf("unexpected help output: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"render-grub-cfg", "--data-label", "TEST_ISO"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("render-grub-cfg returned %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "search --no-floppy --label --set=iso_part TEST_ISO") {
		t.Fatalf("unexpected grub.cfg output: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"init", "--device", "/dev/sdb"}, strings.NewReader("wrong\n"), &stdout, &stderr); code != 1 {
		t.Fatalf("expected abort exit code 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "aborted") {
		t.Fatalf("expected abort message, got %s", stderr.String())
	}
}

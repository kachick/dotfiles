package ietslint

import (
	"strings"
	"testing"
)

func TestParseEvalJobsOutput(t *testing.T) {
	t.Run("all jobs pass", func(t *testing.T) {
		stdout := []byte(
			`{"attr":"checks.x86_64-linux.go-toolchain-sync","drvPath":"/nix/store/aaa.drv"}` + "\n" +
				`{"attr":"devShells.x86_64-linux.default","drvPath":"/nix/store/bbb.drv"}` + "\n",
		)
		stderr := []byte("eval-jobs: 2 jobs, 0 errors, 1.2s, 2 worker processes spawned\n")

		count, err := parseEvalJobsOutput(stdout, stderr)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if count != 2 {
			t.Fatalf("got %d jobs, want 2", count)
		}
	})

	t.Run("job lint error fails even when process exits zero", func(t *testing.T) {
		stdout := []byte(
			`{"attr":"devShells.x86_64-linux.default","error":"error: [large-source-copy] copying ...","fatal":false}` + "\n",
		)

		count, err := parseEvalJobsOutput(stdout, nil)
		if err == nil {
			t.Fatal("expected error for job lint failure, got nil")
		}
		if count != 1 {
			t.Fatalf("got %d jobs, want 1", count)
		}
		if !strings.Contains(err.Error(), "devShells.x86_64-linux.default") || !strings.Contains(err.Error(), "large-source-copy") {
			t.Errorf("error should include attr and lint message, got: %v", err)
		}
	})

	t.Run("stderr warning fails closed", func(t *testing.T) {
		stdout := []byte(`{"attr":"devShells.x86_64-linux.default","drvPath":"/nix/store/aaa.drv"}` + "\n")
		stderr := []byte("warning: /repo/iets.toml: iets does not know the lint 'typo'\n")

		_, err := parseEvalJobsOutput(stdout, stderr)
		if err == nil {
			t.Fatal("expected error for stderr warning, got nil")
		}
		if !strings.Contains(err.Error(), "typo") {
			t.Errorf("error should include warning text, got: %v", err)
		}
	})

	t.Run("zero jobs fails closed", func(t *testing.T) {
		_, err := parseEvalJobsOutput(nil, nil)
		if err == nil {
			t.Fatal("expected error for zero jobs, got nil")
		}
	})

	t.Run("invalid JSON fails", func(t *testing.T) {
		_, err := parseEvalJobsOutput([]byte("not-json\n"), nil)
		if err == nil {
			t.Fatal("expected error for invalid JSON line, got nil")
		}
	})
}

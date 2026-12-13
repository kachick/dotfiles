package gitcmd

import (
	"strings"
	"testing"
)

func TestIsolatedEnv(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"GIT_DIR=.git",
		"GIT_WORK_TREE=/tmp/wt",
		"GIT_INDEX_FILE=/tmp/idx",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_PARAMETERS='color.ui'='false'",
	}
	got := IsolatedEnv(base)
	joined := strings.Join(got, "\n")
	for _, dropped := range []string{"GIT_DIR=", "GIT_WORK_TREE=", "GIT_INDEX_FILE="} {
		if strings.Contains(joined, dropped) {
			t.Errorf("expected %s to be stripped, got:\n%s", dropped, joined)
		}
	}
	for _, kept := range []string{"PATH=/usr/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_PARAMETERS="} {
		if !strings.Contains(joined, kept) {
			t.Errorf("expected %s to be preserved, got:\n%s", kept, joined)
		}
	}
}

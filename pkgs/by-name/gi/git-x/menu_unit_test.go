package main

import (
	"slices"
	"testing"
)

func TestMenuFzfArgs_ShellQuotesSelfExe(t *testing.T) {
	selfExe := `/tmp/dir with $HOME/it's/git-x`
	quoted := `'/tmp/dir with $HOME/it'\''s/git-x'`

	wtArgs := menuWorktreeFzfArgs(selfExe, "")
	wantWT := "--preview=" + quoted + " wt _preview {3}"
	if !slices.Contains(wtArgs, wantWT) {
		t.Errorf("menuWorktreeFzfArgs() = %v, want %q", wtArgs, wantWT)
	}

	tagArgs := menuTagFzfArgs(selfExe, "")
	wantTag := "--preview=" + quoted + " menu _preview-tag {1}"
	if !slices.Contains(tagArgs, wantTag) {
		t.Errorf("menuTagFzfArgs() = %v, want %q", tagArgs, wantTag)
	}
}

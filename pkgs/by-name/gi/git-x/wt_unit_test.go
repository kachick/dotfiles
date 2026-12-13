package main

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/kachick/dotfiles/pkgs/by-name/gi/git-x/internal/gitcmd"
)

func TestGumHelpersAndParsing(t *testing.T) {
	t.Run("parses fzf --print-query --expect output including unmatched query cases", func(t *testing.T) {
		cases := []struct {
			raw  string
			want selectChoice
		}{
			{raw: "\n\n/repo/main\n", want: selectChoice{Query: "", Key: "", Path: "/repo/main"}},
			{raw: "feat\nctrl-x\n/repo/feat\n", want: selectChoice{Query: "feat", Key: "ctrl-x", Path: "/repo/feat"}},
			{raw: "new-br\n\n\n", want: selectChoice{Query: "new-br", Key: "", Path: ""}},
			{raw: "new-br\n", want: selectChoice{Query: "new-br", Key: "", Path: ""}},
			{raw: "\nctrl-a\n\n", want: selectChoice{Query: "", Key: "ctrl-a", Path: ""}},
			{raw: "\nctrl-a\n", want: selectChoice{Query: "", Key: "ctrl-a", Path: ""}},
			{raw: "", want: selectChoice{}},
		}
		for _, tc := range cases {
			if got := parseFzfSelectOutput(tc.raw); got != tc.want {
				t.Errorf("parseFzfSelectOutput(%q) = %+v, want %+v", tc.raw, got, tc.want)
			}
		}
	})

	t.Run("distinguishes unmatched fzf exit 1 with query from cancel exit 130", func(t *testing.T) {
		installFakeTool(t, "fzf", `
printf '%s' "${FAKE_FZF_OUT:-}"
exit "${FAKE_FZF_EXIT:-0}"
`)
		var stderr bytes.Buffer

		t.Setenv("FAKE_FZF_OUT", "feat/new-one\n\n")
		t.Setenv("FAKE_FZF_EXIT", "1")
		got, err := selectMenuItemWithFzf(menuModeWorktrees, menuWorktreeFzfArgs("git-x", ""), strings.NewReader("main\tmain\t/repo/main\n"), &stderr)
		if err != nil {
			t.Fatalf("expected unmatched query on exit 1 to succeed, got %v", err)
		}
		if got.Query != "feat/new-one" || got.Path != "" {
			t.Errorf("got = %+v, want Query=feat/new-one Path=\"\"", got)
		}

		t.Setenv("FAKE_FZF_OUT", "\n\n")
		t.Setenv("FAKE_FZF_EXIT", "1")
		if _, err := selectMenuItemWithFzf(menuModeWorktrees, menuWorktreeFzfArgs("git-x", ""), strings.NewReader("main\tmain\t/repo/main\n"), &stderr); !errors.Is(err, gitcmd.ErrSelectionCanceled) {
			t.Fatalf("expected empty exit 1 to cancel, got %v", err)
		}

		t.Setenv("FAKE_FZF_OUT", "feat/aborted\n\n")
		t.Setenv("FAKE_FZF_EXIT", "130")
		if _, err := selectMenuItemWithFzf(menuModeWorktrees, menuWorktreeFzfArgs("git-x", ""), strings.NewReader("main\tmain\t/repo/main\n"), &stderr); !errors.Is(err, gitcmd.ErrSelectionCanceled) {
			t.Fatalf("expected exit 130 to cancel even with query, got %v", err)
		}
	})

	t.Run("invokes gum choose, input, and confirm with expected args and exit handling", func(t *testing.T) {
		logPath := installFakeGum(t, `
case "$1" in
  choose)
    case "$*" in
      *"--header=Action for"*) echo "Remove worktree" ;;
      *"--header=Add worktree"*) echo "New branch" ;;
      *) exit 1 ;;
    esac
    ;;
  input)
    echo "  feat/from-gum  "
    ;;
  confirm)
    if [ "${GUM_CONFIRM_EXIT:-0}" -ne 0 ]; then
      exit "$GUM_CONFIRM_EXIT"
    fi
    ;;
esac
`)
		var stderr bytes.Buffer

		mode, err := chooseAddModeWithGum(&stderr)
		if err != nil || mode != addModeNew {
			t.Fatalf("chooseAddModeWithGum = (%v, %v), want (addModeNew, nil)", mode, err)
		}

		branch, err := inputNewBranchWithGum(&stderr)
		if err != nil || branch != "feat/from-gum" {
			t.Fatalf("inputNewBranchWithGum = (%q, %v), want (feat/from-gum, nil)", branch, err)
		}

		picked, err := chooseMenuActionWithGum("Action for main", []string{actionLabelRemove}, &stderr)
		if err != nil || picked != actionLabelRemove {
			t.Fatalf("chooseMenuActionWithGum = (%q, %v), want (%q, nil)", picked, err, actionLabelRemove)
		}

		t.Setenv("GUM_CONFIRM_EXIT", "0")
		if ok, err := confirmDirenvAllowWithGum("feat-one", &stderr); err != nil || !ok {
			t.Fatalf("confirmDirenvAllowWithGum (yes) = (%v, %v), want (true, nil)", ok, err)
		}
		if ok, err := confirmCreateWorktreeWithGum("feat/new", &stderr); err != nil || !ok {
			t.Fatalf("confirmCreateWorktreeWithGum (yes) = (%v, %v), want (true, nil)", ok, err)
		}

		t.Setenv("GUM_CONFIRM_EXIT", "1")
		if ok, err := confirmDirenvAllowWithGum("feat-one", &stderr); err != nil || ok {
			t.Fatalf("confirmDirenvAllowWithGum (no) = (%v, %v), want (false, nil)", ok, err)
		}

		t.Setenv("GUM_CONFIRM_EXIT", "130")
		if ok, err := confirmRemoveWorktreeWithGum("feat-one", "feat/one", &stderr); !errors.Is(err, gitcmd.ErrSelectionCanceled) || ok {
			t.Fatalf("confirmRemoveWorktreeWithGum (cancel) = (%v, %v), want (false, ErrSelectionCanceled)", ok, err)
		}

		logged, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read gum args log: %v", err)
		}
		if !strings.Contains(string(logged), "confirm --default=false Allow direnv in feat-one?") {
			t.Errorf("expected fail-closed --default=false in direnv confirm args, got:\n%s", string(logged))
		}
		if !strings.Contains(string(logged), `confirm --default=true Create worktree for "feat/new"?`) {
			t.Errorf("expected --default=true in create worktree confirm args, got:\n%s", string(logged))
		}
		if !strings.Contains(string(logged), "confirm --default=false Remove worktree feat-one (feat/one)?") {
			t.Errorf("expected fail-closed --default=false in remove worktree confirm args, got:\n%s", string(logged))
		}
	})
}

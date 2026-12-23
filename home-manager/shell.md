# Interactive shell

Decision log for the interactive shell and line editor. Read this first when reconsidering the choice.

## Requirements

- Plain GNU bash for scripts, parsing, and agent collaboration. Avoid zsh-only syntax such as `<file` and `read -p` differences.
- Syntax highlighting while typing.
- History substring search like zsh: `e h` finds `echo hello`, and repeated keys swap entries in place.
- Few keystrokes to reach the last or second last command. `Ctrl+R` stays on fzf for broad searches.
- Customization must not destabilize the core shell.

## Current choice

GNU bash with flyline as the interactive line editor only. Scripts and the parser stay on plain bash. Settings live in [bash.nix](./bash.nix).

## Why not

### zsh (used until 2026-12)

- Not bash compatible. The differences confuse both the author and agents.
- Startup gets slow as completions grow. Even with a tuned compinit cache, [bench_shells](../pkgs/by-name/be/bench_shells) showed about 3x the startup time of the bash family.
- The original reason to choose zsh was an old bundled bash on macOS. Darwin support is already dropped.

### brush

- Highlighting works, but there is no history substring search.
- A local fork implemented it, but the substring search shipped by bash itself does not match `e h` against `echo` either. So bash-style search is not a replacement for the zsh behavior.
- Reconsider when brush gets zsh-level history substring search.

### ble.sh

- Loads a large amount of bash code into every interactive session. Rejected since the first evaluation.

## Blockers found with flyline 1.11.0

Observed with the container image in 2026-12. They explain why flyline is only a partial fit.

### Missing feature

- No in-place history substring search. `Up` is a prefix match. The fuzzy search opens a list under the prompt and picks from the bottom, which overlaps with fzf `Ctrl+R` and is slower for the last or second last command.

### Hardcoded UI that cannot be disabled

- Tooltip below the prompt for unknown command words, shown as `unknown`. Non-ASCII command words (such as Japanese) show it immediately because no completion popup hides it.
- Fuzzy history list columns (index, score, age) and the footer `# Fuzzy search: n/m`. The age keeps counting up while the list is open.
- No minimal or opt-in mode. Mouse, custom cursor, easter eggs, newline marker, auto closing quotes, flycomp prompts, popup completion, and inline history metadata are all on by default and each needs a flag in `bash.nix`.

### Interaction

- The auto completion popup steals `Up` and `Enter` from the editing buffer. Closing the popup takes one key press, so fuzzy history search and command execution need two presses. Workaround is `flyline suggestions --auto-suggest false`.
- Fuzzy history `Enter` only copies the entry into the buffer by default. `bash.nix` rebinds `Enter` and `Ctrl+j` to accept and run.

### Compatibility

- Replaces readline entirely. `bind -x`, `.inputrc`, and `fzf` `key-bindings.bash` widgets do not work as before. Each widget needs `flyline key bind` with `runBashCommand`.
- Sends a Secondary Device Attributes query at startup and waits up to 300ms when the terminal does not answer. Plain PTY harnesses such as bench_shells must answer it, otherwise startup looks about 300ms slower. With a real terminal the cost was about 26ms in the measurement.

## Reconsider when

- brush, or another bash compatible shell, ships zsh-level history substring search with highlighting.
- flyline gets an in-place history substring search, or a way to turn off the hardcoded UI above.
- Bash itself gets a line editor with highlighting.

## Fork idea

The needed change is mostly removal: drop the tooltip, history list decorations, popup completion, and animations, then add in-place history substring search. A personal fork or a minimal line editor may be smaller than keeping all the quieting flags.

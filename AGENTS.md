# dotfiles

- Write new scripts, helper CLIs, and non-trivial GitHub Actions `run:` logic in standard-library Go (`cmd/dot-task`, `cmd/ci-build`, or `pkgs/by-name/`) instead of adding `.bash` files or inline shell scripts, keeping `vendorHash = null`.
- Reserve shell scripts strictly for shell rc files, shell functions that change caller state, bootstrap scripts where Go cannot run, or trivial one-to-few-line glue commands.
- Use and define long options (`--foo`) only; avoid short options (`-f`) unless an external tool has no long form.

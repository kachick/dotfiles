# dotfiles

- Write new scripts and helper CLIs in standard-library Go (`cmd/dot-task`, `cmd/ci-build`, or `pkgs/by-name/`) instead of adding `.bash` files or inline shell scripts, keeping `vendorHash = null`.
- Reserve shell scripts strictly for shell rc files, shell functions that change caller state, or bootstrap scripts where Go cannot run.

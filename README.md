# dotfiles

[![Nix](https://github.com/kachick/dotfiles/actions/workflows/nix.yml/badge.svg?branch=main)](https://github.com/kachick/dotfiles/actions/workflows/nix.yml?query=branch%3Amain+)
[![Windows](https://github.com/kachick/dotfiles/actions/workflows/windows.yml/badge.svg?branch=main)](https://github.com/kachick/dotfiles/actions/workflows/windows.yml?query=branch%3Amain+)

Personal dotfiles that can be placed in the public repository\
Also known as [盆栽(bonsai)](https://en.wikipedia.org/wiki/Bonsai) 🌳

## Daily Operations

Apply config (falls back to fzf when host cannot be detected):

```bash
task apply
```

Start a sandbox:

```bash
microvm-sandbox

# Pre-built container
task container:ghcr
```

## Bootstrapping

```bash
# Apply NixOS directly from GitHub
sudo nixos-rebuild switch --flake "github:kachick/dotfiles#$(hostname)" --show-trace

# Apply standalone Home Manager directly from GitHub
nix run 'github:kachick/dotfiles#home-manager' -- switch -b backup --show-trace --flake "github:kachick/dotfiles#${USER}@$(hostname)"

# Browse per-directory guides (nixos/README.md, home-manager/README.md, etc.)
walk ' README'
```

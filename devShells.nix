{ pkgs, nixpkgs, ... }:

{
  default = pkgs.mkShellNoCC {
    env = {
      # Correct pkgs versions in the nixd inlay hints.
      # Use the flake input store path instead of pkgs.path (a path value) to avoid re-copying nixpkgs into the store.
      NIX_PATH = "nixpkgs=${nixpkgs}";

      TYPOS_LSP_PATH = pkgs.lib.getExe pkgs.typos-lsp; # For vscode typos extension

      # Keep Go builds pure Go without requiring a C compiler in mkShellNoCC
      CGO_ENABLED = "0";
    };

    buildInputs =
      (with pkgs; [
        # https://github.com/NixOS/nix/issues/730#issuecomment-162323824
        bashInteractive
        go-task

        nixd
        nixf-diagnose
        nix-update
        flake-edit
        iets

        shellcheck

        desktop-file-utils # `desktop-file-validate` as a linter
        kanata # Enable on devshell for using the --check as a linter

        betterleaks
        typos
        dprint
        yq-go
        zizmor
        rumdl

        # Required by Go package tests (`git-x`, `unlock-ssh-keys`)
        fzf
        direnv
        openssh

        typos-lsp # For zed-editor typos extension
      ])
      ++ [
        pkgs.local.git-x.go
      ]
      ++ (with pkgs.pinned; [
        ghadiag
      ]);
  };
}

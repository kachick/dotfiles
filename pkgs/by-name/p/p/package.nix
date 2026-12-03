{
  writeShellApplication,
  nixpkgs,
}:
writeShellApplication {
  name = "p";
  text = builtins.readFile ./p.bash;
  runtimeEnv = {
    # Intentionally avoiding use of the global NIX_PATH to prevent confusion:
    # * I deliberately don't set this env var on non-NixOS systems, even though home-manager provides a module for it:
    #   https://github.com/nix-community/home-manager/blob/7c1cefb98369cc85440642fdccc1c1394ca6dd2c/modules/misc/nix.nix#L170-L183
    # * On NixOS, it's set by default — my dotfiles assume it points to the stable channel.
    # * Some of my repos define it via flake to provide hints for nixd.
    # TODO: Can I reduce the container image size? It's currently around 400–500 MiB.
    # Use the flake input store path instead of pkgs.path (a path value) to avoid re-copying nixpkgs into the store.
    NIX_PATH = "nixpkgs=${nixpkgs}";
  };
  meta = {
    description = "Wrapper for nix-shell";
  };
}

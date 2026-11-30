{ nixpkgs, home-manager }:
# Temporary: nixpkgs is already 27.05 while the home-manager input is still 26.11.
# Drop this file and the patch once https://github.com/nix-community/home-manager/pull/10233 is merged and flake.lock is updated.
#
# Why not an overlay?: The release mismatch lives in home-manager's own modules, not in nixpkgs packages.
# Why not point the flake input at the PR branch?: The branch also touches docs and flake.lock, and would be pinned to the PR head.
let
  src = nixpkgs.legacyPackages.x86_64-linux.applyPatches {
    name = "home-manager-patched-source";
    src = home-manager;
    patches = [ ./patches/pr-10233-prepare-27.05.patch ];
  };

  # Re-evaluate the upstream flake outputs against the patched source
  patched = (import "${src}/flake.nix").outputs {
    self = patched // {
      outPath = "${src}";
    };
    inherit nixpkgs;
  };
in
patched

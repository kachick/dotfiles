{ ... }:
final: prev:
let
  inherit (prev) lib;
  callPackage = lib.callPackageWith (final // { inherit prev; });
in
# Read all .nix files in this directory except default.nix.
# For temporary version overrides, fall back to `prev.<pkg>` once nixpkgs catches up
# and register the expiry check in checks.nix (`stale-workarounds`) instead of using
# `assert` here, which would abort `nix flake show` and `nix-diff-closures`.
lib.pipe ./. [
  builtins.readDir
  (lib.filterAttrs (
    name: type: type == "regular" && lib.hasSuffix ".nix" name && name != "default.nix"
  ))
  (lib.mapAttrs' (
    name: _type:
    let
      pname = lib.removeSuffix ".nix" name;
    in
    lib.nameValuePair pname (callPackage (./. + "/${name}") { })
  ))
]

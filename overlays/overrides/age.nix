{
  lib,
  prev,
  fetchFromGitHub,
}:

# TODO: Drop this override once nixpkgs merges https://github.com/NixOS/nixpkgs/pull/596128 (age 1.4.0).
assert lib.assertMsg (lib.versionOlder prev.age.version "1.4.0")
  "Drop overlays/overrides/age.nix now that nixpkgs provides age ${prev.age.version}";

prev.age.overrideAttrs (
  finalAttrs: _previousAttrs: {
    version = "1.4.0";

    src = fetchFromGitHub {
      owner = "FiloSottile";
      repo = "age";
      tag = "v${finalAttrs.version}";
      hash = "sha256-nigbTdhVWlG9Hc6zuMg2Fdxub3AxMul9YIlV1yGhKtA=";
    };
  }
)

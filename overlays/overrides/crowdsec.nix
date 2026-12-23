{
  lib,
  prev,
  fetchFromGitHub,
}:

let
  version = "1.8.3";
in
# Bump crowdsec to 1.8.3 temporarily until NixOS/nixpkgs#599051 is merged.
# Keep this manual (outside pkgs/list.json and auto-update workflows) because
# crowdsec is tightly coupled to its NixOS module.
if lib.versionOlder prev.crowdsec.version version then
  prev.crowdsec.overrideAttrs (
    finalAttrs: _prevAttrs: {
      inherit version;
      src = fetchFromGitHub {
        owner = "crowdsecurity";
        repo = "crowdsec";
        tag = "v${finalAttrs.version}";
        hash = "sha256-4x6rkZ+1RR2/vWj90I6TmYlKQYY85tbJvkw9K78ACo0=";
      };
      vendorHash = "sha256-YCRb8GsjOICEDjC2S+o5mF+PMdLiW02kp8L0HsHoVaw=";
    }
  )
else
  prev.crowdsec

{
  lib,
  prev,
  fetchFromGitHub,
}:

# TODO: Drop this override once nixpkgs merges https://github.com/NixOS/nixpkgs/pull/596873 (tailscale 1.106.3).
# Tailscale 1.106.3 adds ML-KEM-768 post-quantum key exchange (Noise IKhfs) to WireGuard handshakes.
assert lib.assertMsg (lib.versionOlder prev.tailscale.version "1.106.3")
  "Drop overlays/overrides/tailscale.nix now that nixpkgs provides tailscale ${prev.tailscale.version}";

prev.tailscale.overrideAttrs (
  finalAttrs: _previousAttrs: {
    version = "1.106.3";

    src = fetchFromGitHub {
      owner = "tailscale";
      repo = "tailscale";
      tag = "v${finalAttrs.version}";
      hash = "sha256-xdNOzdp+ZI4y2zL4nYnvccFxq/cchQ+S3AG3Qwyf2/w=";
    };

    # Both patches from 1.104.7 are included in 1.106.3.
    patches = [ ];

    vendorHash = "sha256-OtxkMh/cpH2wN0+yThIRCVgtTwzK7rCqDl0LDgrVEYg=";
  }
)

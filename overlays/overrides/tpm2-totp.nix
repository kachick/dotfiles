{
  lib,
  prev,
  withPlymouth ? false,
}:

let
  base = prev.tpm2-totp.override { inherit withPlymouth; };
in
# Reassert the cached TOTP message on Plymouth every second while still querying
# the TPM only once per 30s window. Without this, DRM handoffs (simpledrm -> amdgpu)
# or cryptsetup PIN prompts clear the initial message until the next 30s boundary.
if lib.versionOlder base.version "0.3.1" then
  base.overrideAttrs (old: {
    patches = (old.patches or [ ]) ++ [
      ../patches/tpm2-totp-reassert-plymouth-message.patch
    ];
  })
else
  base

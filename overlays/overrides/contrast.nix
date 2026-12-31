{ lib, prev }:

# Fix contrast 0.0.11 build with rustc 1.100+: ashpd 0.9.1 hits a type inference
# regression in SetSelection due to a missing `()` return type annotation.
# See NixOS/nixpkgs#607572 and https://github.com/rust-lang/rust/issues/148922.
if
  prev.contrast.version == "0.0.11" && !(lib.hasInfix "SetSelection" (prev.contrast.postPatch or ""))
then
  prev.contrast.overrideAttrs (oldAttrs: {
    postPatch = (oldAttrs.postPatch or "") + ''
      substituteInPlace "$cargoDepsCopy"/*/ashpd-0.9.1/src/desktop/clipboard.rs \
        --replace-fail 'self.0.call("SetSelection"' 'self.0.call::<()>("SetSelection"'
    '';
  })
else
  prev.contrast

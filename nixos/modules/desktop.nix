{ lib, ... }:
{
  imports = [
    ./desktop-base.nix
    ./tpm2-totp.nix
    ../desktop/vm.nix
    ../desktop/apps.nix
    ../desktop/cosmic.nix
    ../desktop/u2f.nix
  ];

  # Restrict the vfat ESP at /boot to root so /boot/loader/random-seed is not world-readable.
  # Force-override generated hardware-configuration.nix options (typically fmask=0022, dmask=0022).
  fileSystems."/boot".options = lib.mkForce [
    "fmask=0077"
    "dmask=0077"
  ];
}

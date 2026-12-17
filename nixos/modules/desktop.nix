{ ... }:
{
  imports = [
    ./desktop-base.nix
    ./tpm2-totp.nix
    ../desktop/vm.nix
    ../desktop/apps.nix
    ../desktop/u2f.nix
  ];
}

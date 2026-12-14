{ ... }:
{
  imports = [
    ./desktop-base.nix
    ../desktop/vm.nix
    ../desktop/apps.nix
    ../desktop/u2f.nix
  ];
}

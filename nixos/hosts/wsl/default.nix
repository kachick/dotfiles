{
  inputs,
  lib,
  outputs,
  ...
}:

{
  networking.hostName = "wsl";

  imports = [
    outputs.nixosModules.common
    inputs.nixos-wsl.nixosModules.default
    outputs.nixosModules.home-manager
  ];

  wsl.enable = true;

  system.stateVersion = "26.11";

  # Resolvconf is managed by WSL by default.
  # Avoid conflict warning: "systemd-resolved is enabled, but resolv.conf is managed by WSL"
  services.resolved.enable = false;

  # WSL2 is accessed directly from the Windows host without running an SSH daemon.
  services.openssh.enable = false;
  services.fail2ban.enable = false;

  # wsl.defaultUser is `nixos`

  # Do not set `boot.loader.systemd-boot.enable` to avoid conflict between following modules
  #   - https://github.com/nix-community/NixOS-WSL/blob/f373ad59ae5866f0f98216bd5c71526b373450d2/modules/wsl-distro.nix#L69
  #   - https://github.com/NixOS/nixpkgs/blob/96b7a4a148b524ebd667f2ca605ad6ab886c1121/nixos/modules/system/boot/loader/systemd-boot/systemd-boot.nix#L631

  # Required to run VSCode Remote server
  programs.nix-ld = {
    enable = true;
  };

  virtualisation.containers = {
    enable = true;
    policy = lib.importJSON ../../../config/containers/policy.json;
  };

  home-manager.users.nixos = {
    imports = [
      outputs.homeManagerModules.kachick
      outputs.homeManagerModules.linux
      {
        home.username = "nixos";
      }
      outputs.homeManagerModules.wsl
      outputs.homeManagerModules.storage
      outputs.homeManagerModules.messenger
      outputs.homeManagerModules.containers
    ];
  };
}

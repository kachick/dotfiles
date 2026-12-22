{
  outputs,
  ...
}:

{
  # desktop-free is a generic NixOS configuration that contains only free software.
  # This host is primarily used in CI to:
  # 1. Verify the basic desktop configuration set (outputs.nixosModules.desktop)
  # 2. Ensure the system evaluates and builds correctly without unfree packages.
  # 3. Generate binary caches that are safe to distribute publicly without licensing issues.
  networking.hostName = "desktop-free";

  imports = [
    outputs.nixosModules.desktop
    outputs.nixosModules.game
    outputs.nixosModules.hardware
    outputs.nixosModules.swap
    outputs.nixosModules.vulkan-compute
    outputs.nixosModules.owner

    ./hardware-configuration.nix
  ];

  system.stateVersion = "26.11";

  boot.loader.systemd-boot.enable = true;

  swapDevices = [
    {
      device = "/var/lib/swapfile";
      size = 16 * 1024;
    }
  ];
}

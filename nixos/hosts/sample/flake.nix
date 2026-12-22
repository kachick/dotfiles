# This is a sample flake.nix to demonstrate how to inherit configurations from this repository.
#
# Steps to use:
#  1. Copy this file to your project root.
#  2. Generate your hardware config:
#     nixos-generate-config --show-hardware-config > hardware-configuration.nix
#  3. Run dry-run to verify:
#     nix build ".#nixosConfigurations.sample.config.system.build.toplevel" --dry-run

{
  inputs = {
    # 1. Point to this repository.
    #
    # TIPS: Nix sometimes pulls older revisions from its internal cache even after
    #       recreating flake.lock. Using a specific GIT_SHA is the most reliable way.
    #       Example: "github:kachick/dotfiles/0eca03bf838bc6870da6db0cf80aa26dd8cbcddd"
    dotfiles.url = "github:kachick/dotfiles";

    # 2. Inherit nixpkgs and home-manager from dotfiles to ensure consistency
    nixpkgs.follows = "dotfiles/nixpkgs";
    home-manager.follows = "dotfiles/home-manager";
  };

  outputs =
    { nixpkgs, dotfiles, ... }@inputs:
    {
      nixosConfigurations.sample = nixpkgs.lib.nixosSystem {
        system = "x86_64-linux";
        # Important: Pass 'dotfiles' as 'outputs' to specialArgs for internal module imports
        specialArgs = {
          inherit inputs;
          outputs = dotfiles;
          overlays = [ dotfiles.overlays.default ];
        };
        modules = [
          # Import modules from the dotfiles input
          # Note: These modules automatically include dependencies (Home Manager, Overlays, Bootloader)

          # Be careful to add unfree packages if you want to use them in CI.
          # You can easily add your own unfree packages by:
          #   nixpkgs.allowedUnfreePackageNames = [ "steam" ];
          # This list will be merged with the default allowed packages.

          # Generic AMD PC desktop stack using only free software
          dotfiles.nixosModules.desktop # Desktop set (Includes common. Comment out for servers)
          dotfiles.nixosModules.game # Free gaming stack (Gamescope, Gamemode, etc.)
          dotfiles.nixosModules.hardware # Shared hardware tweaks (Keyboard remaps, etc.)
          dotfiles.nixosModules.swap # zswap + systemd-oomd defaults
          dotfiles.nixosModules.vulkan-compute # Vulkan ICDs and llama-cpp-vulkan
          dotfiles.nixosModules.ephemeral

          # Import your own hardware configuration
          ./hardware-configuration.nix

          # Define generic AMD machine settings (ready to customize for real hardware)
          (
            { ... }:
            {
              networking.hostName = "sample";
              system.stateVersion = "26.11";

              # Load amdgpu early for clean high-DPI console and Plymouth rendering
              boot.initrd.kernelModules = [ "amdgpu" ];
              boot.loader.systemd-boot = {
                enable = true;
                configurationLimit = 10;
              };

              services.xserver.videoDrivers = [ "amdgpu" ];
              services.fstrim.enable = true;
              services.fwupd.enable = true;

              # Backing swap file for zswap
              swapDevices = [
                {
                  device = "/var/lib/swapfile";
                  size = 16 * 1024;
                }
              ];

              # Grant sudo access because visitor is the sole user on this sample host.
              users.users.visitor.extraGroups = [ "wheel" ];
            }
          )
        ];
      };
    };
}

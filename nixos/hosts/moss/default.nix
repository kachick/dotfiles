{
  lib,
  pkgs,
  outputs,
  ...
}:

{
  # ThinkPad E14 Gen 5 (AMD),
  # but replaced unstable RTL8852CE with AX210NGW. See GH-663
  networking.hostName = "moss";

  imports = [
    outputs.nixosModules.desktop
    outputs.nixosModules.desktop-unfree
    outputs.nixosModules.game
    outputs.nixosModules.game-unfree
    outputs.nixosModules.hardware
    outputs.nixosModules.cloudflare-warp
    outputs.nixosModules.swap
    outputs.nixosModules.vulkan-compute
    ../../desktop/owner.nix

    ./hardware-configuration.nix
    ./fingerprint.nix
  ];

  system.stateVersion = "24.11"; # NOTE: DON'T update this string even if new versions were enabled. See comments in generic/default.nix for details.

  # Apply better fonts for non X consoles
  # https://github.com/NixOS/nixpkgs/issues/219239
  boot.initrd.kernelModules = [ "amdgpu" ];

  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/system/boot/luksroot.nix
  boot.initrd.luks.devices."luks-9a5e32e7-57f4-4c91-b605-29857a3a377d" = {
    allowDiscards = true; # See GH-1555 for the background

    bypassWorkqueues = true;

    # Unlock via enrolled FIDO2 tokens in systemd stage 1, falling back to
    # passphrase after 10s when no key is attached.
    crypttabExtraOpts = [
      "fido2-device=auto"
      "token-timeout=10"
    ];
  };

  boot.loader.systemd-boot = {
    enable = true;
    # https://discourse.nixos.org/t/no-space-left-on-boot/24019/20
    configurationLimit = 10;
  };

  services.xserver.videoDrivers = [ "amdgpu" ];

  services.fstrim.enable = true;

  services.fwupd.enable = true;

  # Backing swap file for zswap; hibernation is not used, so it does not need to exceed RAM.
  # See also: https://chrisdown.name/ja/2018/01/02/in-defence-of-swap.html
  swapDevices = [
    {
      device = "/var/lib/swapfile";
      size = 16 * 1024;
    }
  ];

  # Don't use this charge_control_*_threshold config for now, while GNOME and UPower integrations are working
  # However GNOME's "Preserve Battery Health" seems incomplete the UI and behavior for me.
  # Keep in mind for below links
  # - https://gitlab.gnome.org/GNOME/gnome-control-center/-/merge_requests/2176
  # - https://gitlab.gnome.org/GNOME/gnome-control-center/-/issues/2553
  # - https://gitlab.gnome.org/GNOME/gnome-control-center/-/issues/3456
  # - https://gitlab.gnome.org/GNOME/gnome-shell/-/issues/7904
  # - https://gitlab.gnome.org/GNOME/gnome-shell/-/issues/5429
  # - https://gitlab.gnome.org/GNOME/gnome-shell/-/issues/5228
  # You can manually check the current value with `ls`, `cat` the /sys/class/power_supply/BAT0/ files or `upower --dump`
  # And you can watch the GNOME changed value with `upower --monitor-detail`.
  # `dconf watch /` cannot support this UPower integrations.
  #
  # # Don't use TLP on this device.
  # systemd.services.battery-charge-threshold = {
  #   description = "Limit battery charging on power-profiles-daemon for longevity";
  #   script = ''
  #     echo 40 | tee /sys/class/power_supply/BAT0/charge_control_start_threshold
  #     echo 80 | tee /sys/class/power_supply/BAT0/charge_control_end_threshold
  #   '';
  #   wantedBy = [ "multi-user.target" ];
  # };

  services.udev.extraHwdb = lib.mkAfter ''
    evdev:name:AT Translated Set 2 keyboard:*
      KEYBOARD_KEY_3a=leftctrl # original: capslock
  '';

  environment.systemPackages = with pkgs; [
    # Prefer "AVX2" rather than "ZEN3". Because of ZEN3 does not need workaround about PEXT problems
    # See also https://yaneuraou.yaneu.com/2020/08/02/yaneuraou-ryzen-threadripper-3990x-optimization/
    local.yaneuraou-avx2 # For AMD Ryzen 5 7530U

    local.hcpu_shogi
  ];

  # Keep llama-plamo on CPU while keeping the Vulkan build for CLI and VLM workloads.
  # Ryzen 5 7530U (Barcelo Vega 7) shares the same GCN5/RADV architecture as algae (see 2026-12 benchmark notes there).
  # Re-benchmark and remove this override if Mesa/RADV or llama.cpp fixes GCN5 token generation speed.
  home-manager.sharedModules = [
    (
      { lib, ... }:
      {
        dotfiles.llama-cpp.plamoDevice = "none";

        # Enable screen idle lock (30m) and battery sleep (60m) for energy saving
        # and theft protection now that LUKS2 disk encryption is enabled.
        # Keep sleep-inactive-ac-timeout disabled to match algae.
        dconf.settings = {
          "org/gnome/desktop/session".idle-delay = lib.hm.gvariant.mkUint32 (30 * 60);
          "org/gnome/settings-daemon/plugins/power".sleep-inactive-battery-timeout = 60 * 60;
        };
      }
    )
  ];
}

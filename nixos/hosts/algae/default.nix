{
  lib,
  pkgs,
  outputs,
  ...
}:

{
  networking.hostName = "algae";

  imports = [
    outputs.nixosModules.desktop
    outputs.nixosModules.desktop-unfree
    outputs.nixosModules.game
    outputs.nixosModules.game-unfree
    outputs.nixosModules.hardware
    outputs.nixosModules.cloudflare-warp
    outputs.nixosModules.swap
    outputs.nixosModules.tpm2-totp
    outputs.nixosModules.vulkan-compute
    ../../desktop/owner.nix

    ./hardware-configuration.nix
  ];

  system.stateVersion = "24.11"; # NOTE: DON'T update this string even if new versions were enabled. See comments in generic/default.nix for details.

  # Apply better fonts for non X consoles
  # https://github.com/NixOS/nixpkgs/issues/219239
  boot.initrd.kernelModules = [ "amdgpu" ];

  # Plymouth's 192 DPI auto-scale leaves 27"/32" 4K desktop displays at 1x,
  # making LUKS prompts and tpm2-totp codes hard to spot.
  boot.plymouth.extraConfig = "DeviceScale=2";

  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/system/boot/luksroot.nix
  boot.initrd.luks.devices."luks-9b94a10b-7ca3-4e4f-b52d-b1cf5104b519" = {
    # fstrim is enabled weekly by default:
    # https://github.com/NixOS/nixpkgs/blob/35b4600dfe916d64506ad6dfad275faeca833a6f/nixos/modules/services/misc/fstrim.nix#L16-L22
    # Check "Size/Capacity" and "Utilization" via: sudo smartctl -a /dev/nvme0n1
    # To run fstrim immediately: sudo fstrim -av
    allowDiscards = true; # See GH-1555 for the background

    bypassWorkqueues = true;

    # Unlock via enrolled FIDO2 tokens in systemd stage 1, falling back to
    # passphrase after 10s when no key is attached.
    crypttabExtraOpts = [
      "fido2-device=auto"
      "token-timeout=10"
    ];
  };

  # Unlock the secondary SSD in stage 2 using a keyfile on the encrypted root
  # instead of prompting for two LUKS passphrases in parallel during initrd.
  environment.etc."crypttab".text = ''
    archive UUID=4ee41fba-4ab8-4865-8521-acfe56022ae0 /etc/cryptsetup-keys.d/archive.key discard,no-read-workqueue,no-write-workqueue
  '';

  # GVfs hides /mnt/* mounts by default; expose the archive drive in Nautilus.
  fileSystems."/mnt/archive".options = [ "x-gvfs-show" ];

  boot.loader.systemd-boot = {
    enable = true;
    configurationLimit = 20;
  };

  services.xserver.videoDrivers = [ "amdgpu" ];

  services.fstrim.enable = true;

  services.fwupd.enable = true;

  systemd.tmpfiles.rules = [
    # Ensure VM disk image storage directory on the secondary SATA SSD
    "d /mnt/archive/libvirt/images 0770 root libvirtd -"
    # Shared ISO installation media storage readable by all users and writable by libvirtd
    "d /mnt/archive/libvirt/isos 0775 root libvirtd -"
    # Shared archive storage writable by owner and read-only for other users
    "d /mnt/archive/shared 0755 owner users -"
  ];

  # Enable swap file for hibernation.
  # The size should be larger than physical RAM (32GiB) to ensure hibernation works reliably.
  # See also: https://chrisdown.name/ja/2018/01/02/in-defence-of-swap.html
  swapDevices = [
    {
      device = "/var/lib/swapfile";
      size = 38 * 1024;
    }
  ];

  # Required to reboot if you want to apply changes
  # Prevent GH-894
  # https://askubuntu.com/a/1446653
  services.udev.extraRules = lib.mkAfter ''
    # Enable USB port 3 wakeup
    ACTION=="add", SUBSYSTEM=="usb", DRIVERS=="usb", ATTRS{idVendor}=="2109", ATTRS{idProduct}=="2817", ATTRS{busnum}=="3", ATTR{power/wakeup}="enabled"
    # Disable USB Switcher wakeup
    ACTION=="add", SUBSYSTEM=="usb", DRIVERS=="usb", ATTRS{idVendor}=="0bda", ATTRS{idProduct}=="5411", ATTR{power/wakeup}="disabled"
    # Enable trackball - "Kensington SlimBlade Pro Trackball(Wired)" wakeup
    ACTION=="add", SUBSYSTEM=="usb", DRIVERS=="usb", ATTRS{idVendor}=="047d", ATTRS{idProduct}=="80d7", ATTR{power/wakeup}="enabled"
    # Enable keyboard - "REALFORCE 87 US" wakeup
    ACTION=="add", SUBSYSTEM=="usb", DRIVERS=="usb", ATTRS{idVendor}=="0853", ATTRS{idProduct}=="0146", ATTR{power/wakeup}="enabled"
    # Enable keyboard - "ThinkPad Compact USB Keyboard with TrackPoint" wakeup
    ACTION=="add", SUBSYSTEM=="usb", DRIVERS=="usb", ATTRS{idVendor}=="17ef", ATTRS{idProduct}=="6047", ATTR{power/wakeup}="enabled"
  '';

  # Useful to free up space, however running it causes the device to freeze with high I/O :<
  # However I may need to enable this on algae again, 1 TiB disk is too small for Nix Life
  # nix.optimise = {
  #   automatic = true;
  #   # It seems the timezone is handled automatically, so don't manually adjust with +09:00
  #   dates = [ "26:30" ];
  # };

  environment.systemPackages = with pkgs; [
    # See also https://yaneuraou.yaneu.com/2020/08/02/yaneuraou-ryzen-threadripper-3990x-optimization/
    # Although the CPU is ZEN2, we use AVX2 to leverage the GHA cache and avoid long local builds.
    # Standard GHA runners (ubuntu-*) support AVX2, allowing us to run installCheckPhase in CI.
    local.yaneuraou-avx2 # For AMD Ryzen 7 4700GE

    local.hcpu_shogi
  ];

  # Keep llama-plamo on CPU while keeping the Vulkan build for CLI and VLM workloads.
  # Benchmarked on this host (Ryzen 7 4700GE / RADV Renoir Vega 8, 2026-12) with plamo-3-translate-0.8b Q4_K_M:
  # - CPU (BLAS): pp512 410 t/s, pp2048 348 t/s, tg128 47.9 t/s
  # - Vulkan (-ngl 99): pp512 516 t/s, pp2048 452 t/s, tg128 15.3 t/s (MUL_MAT_VEC stuck around ~7.5 GB/s over GTT; int dot unsupported)
  # - Vulkan build with --device none: pp512 433 t/s, tg64 40.9 t/s
  # Re-benchmark and remove this override if Mesa/RADV or llama.cpp fixes GCN5 token generation speed.
  home-manager.sharedModules = [
    {
      dotfiles.llama-cpp.plamoDevice = "none";
    }
  ];

  # Use WQHD on this 4K desktop host instead of the shared FHD default.
  programs.gamescope.args = [
    "--output-width"
    "2560"
    "--output-height"
    "1440"
    "--nested-width"
    "2560"
    "--nested-height"
    "1440"
    "--nested-refresh"
    "60"
    "--nested-unfocused-refresh"
    "15"
  ];
}

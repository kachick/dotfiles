{
  modulesPath,
  lib,
  pkgs,
  outputs,
  ...
}:

let
  mkUser = import ../../desktop/mkUser.nix { inherit lib; };

  findAndLoopIso = pkgs.writeShellApplication {
    name = "find-and-loop-iso";
    runtimeInputs = [
      pkgs.coreutils
      pkgs.systemd
      pkgs.util-linux
    ];
    text = builtins.readFile ./find-and-loop-iso.bash;
  };

  startLlamaPlamo = pkgs.writeShellApplication {
    name = "start-llama-plamo";
    runtimeInputs = [
      pkgs.llama-cpp
      pkgs.local.plamo
    ];
    text = builtins.readFile ./start-llama-plamo.bash;
  };
in
{
  imports = [
    # Strictly follow the "Nix Flakes" section of the Wiki
    (modulesPath + "/installer/cd-dvd/installation-cd-minimal.nix")

    # Project specific desktop base (excludes VM stack and daily apps) and keyboard hwdb remaps
    outputs.nixosModules.desktop-base
    outputs.nixosModules.hardware
  ];

  programs.command-not-found.enable = false; # TODO: Reconsider once https://github.com/NixOS/nixpkgs/pull/512785 has available

  # Match NixOS 26.11 default recommendation and prevent evaluation warning
  boot.zfs.forceImportRoot = false;

  # Favor fast local rebuilds over maximum compression (nixpkgs defaults to level 19)
  isoImage.squashfsCompression = "zstd -Xcompression-level 1";

  # Override installation-cd-minimal.nix's "minimal" edition so ISO filenames
  # and MultiOS-USB auto-detect entries clearly say "live".
  isoImage.edition = "live";

  # Lead with "Live" instead of nixpkgs's default " Installer" suffix so the boot
  # menu makes it clear this entry starts a live session without touching disks.
  isoImage.prependToMenuLabel = "Live ";
  isoImage.appendToMenuLabel = " (Recovery & Installer)";

  # Wiki "SSH" section: Enable SSH for the live user (root SSH stays disabled via PermitRootLogin = "no")
  systemd.services.sshd.wantedBy = lib.mkForce [ "multi-user.target" ];

  # Live user has no password, so auto-login into the desktop session on boot.
  services.displayManager.autoLogin = {
    enable = true;
    user = "nixos";
  };

  # Project specific requirement: Use sudo-rs (project standard) without password
  # Explicitly force sudo-rs to resolve conflict with standard sudo in the ISO profile
  security.sudo.enable = lib.mkForce false;
  security.sudo-rs = {
    enable = lib.mkForce true;
    wheelNeedsPassword = false;
  };

  # Match installation-cd-graphical-base.nix so wheel users in the passwordless
  # live session are not blocked by polkit password dialogs (udisks2, GVfs, pkexec).
  security.polkit.extraConfig = ''
    polkit.addRule(function(action, subject) {
      if (subject.isInGroup("wheel")) {
        return polkit.Result.YES;
      }
    });
  '';

  # Set up the 'nixos' user using the project's standard mkUser helper.
  # This keeps default group memberships consistent with owner and ephemeral users.
  users.users.nixos = mkUser {
    description = "NixOS Live User";
    extraGroups = [
      "wheel"
    ];
    openssh.authorizedKeys.keys = import ../../../config/ssh/keys.nix;
  };

  # Allow the live user to manage Tailscale (including tailscale-systray) without sudo.
  services.tailscale.extraSetFlags = [ "--operator=nixos" ];

  environment.systemPackages = with pkgs; [
    # Keep explicitly so GUI disk/LUKS management stays available even if the desktop environment changes.
    gnome-disk-utility
    tpm2-tools
  ];

  # Exclude test containerd daemon from the recovery Live CD.
  virtualisation.containerd.enable = lib.mkForce false;

  # Support loopback ISO boot (e.g. MultiOS-USB) under systemd initrd.
  # Upstream nixpkgs skips `/boot/grub/loopback.cfg` when systemd initrd is enabled,
  # and stage 1 does not yet attach `findiso=` or bundle exfat in initrd.
  # When GRUB runs in UEFI Secure Boot lockdown, warn before loading the unsigned
  # NixOS kernel so the menu points straight to UEFI setup instead of failing silently.
  isoImage.contents = [
    {
      source = pkgs.writeText "loopback.cfg" ''
        if [ "$lockdown" = "y" ]; then
          set timeout=-1
          menuentry 'Secure Boot is ON: NixOS Live ISO needs Secure Boot OFF.' {
            true
          }
          menuentry 'Disable Secure Boot in UEFI, finish setup, then turn it back ON.' {
            true
          }
          menuentry 'Reboot to UEFI Firmware Setup' --class settings {
            fwsetup
          }
          submenu 'Continue to NixOS boot menu anyway ->' {
            source /EFI/BOOT/grub.cfg
          }
        else
          source /EFI/BOOT/grub.cfg
        fi
      '';
      target = "/boot/grub/loopback.cfg";
    }
  ];

  boot.initrd = {
    # nixpkgs's exfat.nix does not add initrd modules via supportedFilesystems,
    # so load exfat and its default UTF-8 NLS table explicitly for MultiOS-USB.
    kernelModules = [
      "loop"
      "exfat"
      "nls_utf8"
    ];
    supportedFilesystems = [
      "exfat"
      "ext4"
    ];
    systemd = {
      storePaths = [ findAndLoopIso ];
      services.loopback-iso-finder = {
        description = "Loop-mount ISO file from GRUB findiso";
        wantedBy = [ "initrd.target" ];
        before = [
          "sysroot.mount"
          "sysroot-iso.mount"
        ];
        after = [ "systemd-udevd.service" ];
        unitConfig = {
          DefaultDependencies = false;
          # Skip entirely on normal direct-burn ISO or VM boots.
          ConditionKernelCommandLine = "findiso";
        };
        serviceConfig = {
          Type = "oneshot";
          RemainAfterExit = true;
          ExecStart = lib.getExe findAndLoopIso;
        };
      };
    };
  };

  # Auto-mount an optional 3rd USB partition labeled SHARED_DATA read-write so
  # both daily host usage and Live CD sessions share a writable space while the
  # MultiOS-USB ISO partition stays read-only at /run/loopback-host.
  # Wrap with mkImageMediaOverride to match installation-cd-base.nix's fileSystems priority.
  fileSystems = lib.mkImageMediaOverride {
    "/mnt/shared" = {
      device = "/dev/disk/by-label/SHARED_DATA";
      fsType = "exfat";
      options = [
        "rw"
        "nofail"
        "x-systemd.automount"
        "x-systemd.device-timeout=2s"
        # GVfs hides /mnt/* mounts by default; expose this shared partition in Nautilus.
        "x-gvfs-show"
        # Grant read-write access to the `users` group (gid 100) without assuming
        # a fixed UID for the live `nixos` user.
        "gid=100"
        "dmask=0002"
        "fmask=0113"
      ];
    };
  };

  # Apply home-manager settings to 'nixos' user for ephemeral desktop experience
  home-manager.users.nixos = {
    imports = [
      ../../../home-manager/ephemeral.nix
      ../../../home-manager/nixos-desktop-base.nix
      {
        home.username = "nixos";
        # Avoid downloading a large GGUF model into tmpfs on Live CD boot,
        # while still loading a pre-placed local GGUF from the USB partitions.
        systemd.user.services.llama-plamo = {
          # Skip plamo.nix's ExecStartPre so offline Live USB boots use the local GGUF without touching the network.
          Service.ExecStartPre = lib.mkForce [ ];
          Service.ExecStart = lib.mkForce (lib.getExe startLlamaPlamo);
          Install.WantedBy = lib.mkForce [ ];
        };
        systemd.user.services.llama-plamo-offline-autostart = {
          Unit = {
            Description = "Auto-start llama-plamo when a local GGUF exists on the Live USB";
            ConditionPathExistsGlob = [
              "|/mnt/shared/models/*plamo-3-translate-0.8b*.gguf"
              "|/mnt/shared/*plamo-3-translate-0.8b*.gguf"
              "|/run/loopback-host/models/*plamo-3-translate-0.8b*.gguf"
              "|/run/loopback-host/*plamo-3-translate-0.8b*.gguf"
            ];
          };
          Service = {
            Type = "oneshot";
            # Trigger via systemctl instead of Unit.Wants because systemd still starts
            # Wanted units even when Condition* evaluates to false.
            ExecStart = "${pkgs.systemd}/bin/systemctl --user start --no-block llama-plamo.service";
          };
          Install = {
            WantedBy = [ "default.target" ];
          };
        };
      }
    ];
  };

  system.stateVersion = "26.11";

  # Disable to avoid SC2174 for `mkdir -m 0700 -p /root/.nix-defexpr`
  # Revisit once using 26.11 or later
  systemd.enableStrictShellChecks = lib.mkForce false;
}

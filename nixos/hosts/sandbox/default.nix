{
  lib,
  pkgs,
  inputs,
  outputs,
  ...
}:

{
  networking.hostName = "sandbox";

  imports = [
    inputs.microvm.nixosModules.microvm
    outputs.nixosModules.common
    outputs.nixosModules.home-manager
  ];

  system.stateVersion = "26.11";

  # Quiet kernel and initrd boot logs for fast startup
  boot.consoleLogLevel = 3;
  boot.kernelParams = [
    "quiet"
    "systemd.show_status=auto"
  ];

  # Enable OpenSSH for background exec/ssh over localhost port forwarding.
  # Inherits PasswordAuthentication = false and PermitRootLogin = "no" from nixos/configuration.nix.
  # Disable PerSourcePenalties because SLiRP forwards every host connection from 10.0.2.2,
  # so a few preauth probes or auth failures would otherwise lock out all host access.
  services.openssh = {
    enable = true;
    # SLiRP port forwarding delivers host SSH connections on net0.
    openFirewall = true;
    settings.PerSourcePenalties = "no";
    # Accept both configured keys and the per-instance ephemeral key written under /run.
    authorizedKeysFiles = lib.mkForce [
      "/etc/ssh/authorized_keys.d/%u"
      "/run/microvm-sandbox/authorized_keys"
    ];
  };

  # Disable background daemons not needed in ephemeral sandbox
  services.crowdsec.enable = false;
  services.logrotate.enable = false;

  # Auto-optimise store does not work with writableStoreOverlay
  nix.optimise.automatic = lib.mkForce false;
  nix.settings.auto-optimise-store = lib.mkForce false;

  microvm = {
    # Using QEMU instead of Cloud-Hypervisor:
    # - Cloud-Hypervisor does not support user-mode SLiRP networking (type = "user"),
    #   requiring host root/TAP privileges.
    # - Cloud-Hypervisor only supports virtiofs shares (no built-in 9p), requiring
    #   a separate host-side virtiofsd daemon.
    # Consider switching if microvm.nix or Cloud-Hypervisor gains unprivileged user networking.
    hypervisor = "qemu";
    mem = 4096;
    vcpu = 4;

    # Tier A sandbox (untrusted code containment):
    # Share only read-only host nix-store and system profile by default.
    # Host directories are never mounted by default; use `microvm-sandbox up --mount <DIR>`
    # to expose a single directory at /home/visitor/workspace.
    shares = [
      {
        tag = "ro-store";
        source = "/nix/store";
        mountPoint = "/nix/.ro-store";
        proto = "9p";
        readOnly = true;
      }
      {
        tag = "host-sw";
        source = "/run/current-system/sw";
        mountPoint = "/run/host-system-sw";
        proto = "9p";
        readOnly = true;
      }
    ];

    # Volatile writable overlay for /nix/store
    writableStoreOverlay = "/nix/.rw-store";

    # Avoid dropping socket files into current working directory
    socket = null;

    # Rootless user networking (SLiRP).
    # microvm-sandbox patches this with `restrict=on` by default so guest code
    # cannot reach host 127.0.0.1, LAN, or Tailscale unless `--allow-net` is passed.
    # `--allow-net` keeps plain SLiRP because QEMU has no CIDR filter,
    # sandbox-host-dns needs gateway port 5354, and guest firewall rules cannot
    # block `visitor` (passwordless sudo-rs).
    interfaces = [
      {
        type = "user";
        id = "net0";
        mac = "02:00:00:01:01:01";
      }
    ];
  };

  # Ephemeral writable overlay for /nix/store backed by tmpfs
  fileSystems."/nix/.rw-store" = {
    device = "tmpfs";
    fsType = "tmpfs";
    options = [
      "size=2G"
      "mode=0755"
    ];
    neededForBoot = true;
  };

  # Autologin directly to visitor on serial console after home-manager finishes setup.
  # Use xterm-256color instead of linux because QEMU stdio renders in the host terminal emulator;
  # TERM=linux skips Home Manager's starship init and triggers adjust_to_linux_vt.
  systemd.services."serial-getty@" = {
    after = [ "home-manager-visitor.service" ];
    wants = [ "home-manager-visitor.service" ];
    serviceConfig = {
      ExecStart = [
        ""
        "${pkgs.util-linux}/sbin/agetty --autologin visitor --noclear --keep-baud 115200,38400,9600 - xterm-256color"
      ];
    };
  };

  # Order sshd after UID sync, ephemeral key setup, and home-manager activation
  # so SSH logins see final UID, shell setup, and per-instance key.
  systemd.services.sshd = {
    after = [
      "sync-user-uid.service"
      "install-ssh-auth.service"
      "home-manager-visitor.service"
    ];
    wants = [
      "sync-user-uid.service"
      "install-ssh-auth.service"
      "home-manager-visitor.service"
    ];
  };

  # Read the optional per-instance public key from a read-only 9p share and unmount immediately.
  systemd.services."install-ssh-auth" = {
    description = "Install per-instance ephemeral SSH public key";
    wantedBy = [ "multi-user.target" ];
    before = [ "sshd.service" ];
    after = [ "local-fs.target" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${lib.getExe pkgs.local.nixos-helper} sandbox-install-ssh-key --mount ${pkgs.util-linux}/bin/mount --umount ${pkgs.util-linux}/bin/umount";
      StandardOutput = "journal+console";
      StandardError = "journal+console";
    };
  };

  # Ensure user state directories exist and owned by visitor before home-manager activation script runs
  # The '+' prefix runs commands with full root privileges even when Service.User is 'visitor'.
  systemd.services."home-manager-visitor" = {
    after = [ "sync-user-uid.service" ];
    wants = [ "sync-user-uid.service" ];
    serviceConfig = {
      ExecStartPre = [
        "+${pkgs.coreutils}/bin/mkdir -p /home/visitor/.local/state/nix/profiles /home/visitor/.local/state/home-manager/gcroots /home/visitor/repos"
        "+${pkgs.coreutils}/bin/chown visitor:users /home/visitor /home/visitor/repos"
        "+${pkgs.coreutils}/bin/chown -R visitor:users /home/visitor/.local"
      ];
      StandardOutput = "journal+console";
      StandardError = "journal+console";
    };
  };

  # Mount optional per-instance workspace 9p share when launched with --mount
  systemd.services."mount-workspace" = {
    description = "Mount optional 9p workspace share at /home/visitor/workspace";
    wantedBy = [ "multi-user.target" ];
    before = [ "sync-user-uid.service" ];
    after = [ "local-fs.target" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${lib.getExe pkgs.local.nixos-helper} sandbox-mount-workspace --mount ${pkgs.util-linux}/bin/mount";
      StandardOutput = "journal+console";
      StandardError = "journal+console";
    };
  };

  # Dynamically synchronize sandbox user UID to match mounted host directory ownership
  # This avoids hardcoding host-specific numeric UIDs while ensuring seamless write access.
  systemd.services."sync-user-uid" = {
    description = "Synchronize guest user UID with mounted host directory";
    wantedBy = [ "multi-user.target" ];
    before = [ "home-manager-visitor.service" ];
    after = [
      "local-fs.target"
      "mount-workspace.service"
    ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${lib.getExe pkgs.local.nixos-helper} sandbox-sync-user-uid --mountpoint ${pkgs.util-linux}/bin/mountpoint";
      StandardOutput = "journal+console";
      StandardError = "journal+console";
    };
  };

  # Route guest DNS through the default gateway when the host exposes a DNS proxy on port 5354.
  #
  # WHY DNAT port 53 to 5354 instead of querying port 53 or hardcoding IPs:
  # libslirp intercepts packets sent to the gateway on port 53 and forwards them to the
  # first nameserver in host /etc/resolv.conf, which breaks when an inactive VPN entry sits
  # at the top. Redirecting gateway port 53 to 5354 in guest OUTPUT bypasses that hijack
  # while probing the runtime default gateway avoids hardcoded subnets and keeps DHCP DNS
  # untouched on hosts without the proxy.
  systemd.services."sandbox-host-dns" = {
    description = "Prefer host DNS proxy at default gateway when available";
    wantedBy = [ "multi-user.target" ];
    after = [
      "systemd-networkd.service"
      "systemd-resolved.service"
    ];
    wants = [
      "systemd-networkd.service"
      "systemd-resolved.service"
    ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${lib.getExe pkgs.local.nixos-helper} sandbox-host-dns --ip ${pkgs.iproute2}/bin/ip --iptables ${pkgs.iptables}/bin/iptables --resolvectl ${pkgs.systemd}/bin/resolvectl --proxy-port 5354";
    };
  };

  # Normal user account in sandbox without hardcoded UID
  users.users.visitor = {
    isNormalUser = true;
    createHome = true;
    home = "/home/visitor";
    extraGroups = [ "wheel" ];
    password = "";
    shell = pkgs.zsh;
    openssh.authorizedKeys.keys = import ../../../config/ssh/keys.nix;
  };

  security.sudo.enable = lib.mkForce false;
  security.sudo-rs = {
    enable = lib.mkForce true;
    wheelNeedsPassword = false;
  };
  security.pam.services.login.allowNullPassword = true;

  # Suppress zsh-newuser-install wizard and export ZDOTDIR for instant shell readiness
  programs.zsh = {
    enable = true;
    shellInit = ''
      zsh-newuser-install() { :; }
    '';
  };
  environment.etc."zshenv".text = ''
    export ZDOTDIR="''${XDG_CONFIG_HOME:-$HOME/.config}/zsh"
  '';

  # Expose host-installed tools (such as antigravity-cli on unfree desktop hosts)
  # without baking unfree packages into the sandbox closure.
  # Append via extraInit rather than prepending via home.sessionPath so guest
  # /run/wrappers/bin (setuid sudo) and guest profiles keep precedence.
  environment.extraInit = lib.mkAfter ''
    export PATH="$PATH:/run/host-system-sw/bin"
  '';

  home-manager.users.visitor = {
    imports = [
      outputs.homeManagerModules.ephemeral
      outputs.homeManagerModules.dev
      outputs.homeManagerModules.containers
      ({ ... }: {
        # The host repos mount creates /home/visitor/repos before HM activation.
        # Disable repos/.keep to avoid permission errors when managing repos directory.
        home.file."repos/.keep".enable = false;

        # Disable 9p-slow compinit in sandbox for instant shell startup
        programs.zsh.enableCompletion = lib.mkForce false;

        # Skip local translation server in the offline-by-default ephemeral sandbox
        dotfiles.llama-cpp.enable = false;
      })
    ];
  };
}

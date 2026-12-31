# Edit this configuration file to define what should be installed on
# your system.  Help is available in the configuration.nix(5) man page
# and in the NixOS manual (accessible by running ‘nixos-help’).

{
  config,
  lib,
  pkgs,
  outputs,
  overlays ? [ outputs.overlays.default ],
  ...
}:
{
  imports = [
    (import ./console.nix { inherit pkgs; })
    (import ./locale.nix { })
    ./nix.nix
    ./modules/allow-unfree.nix
  ];

  # Bootloader.
  boot.loader.efi.canTouchEfiVariables = true;

  # Clear /tmp on boot to break the loop where weekly nix-gc updates atime on
  # /tmp/*/result gcroots before systemd-tmpfiles' 10-day cleanup runs.
  # Keep /tmp on disk instead of useTmpfs so large builds do not hit RAM limits.
  boot.tmp.cleanOnBoot = true;

  # GH-1255 for HDD
  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/hardware/iosched.nix
  hardware.block.defaultSchedulerRotational = "bfq";

  # Configure network proxy if necessary
  # networking.proxy.default = "http://user:password@proxy.example.com:8080/";
  # networking.proxy.noProxy = "127.0.0.1,localhost,internal.domain";

  # TODO: Reconsider to set UTC for servers
  time.timeZone = "Asia/Tokyo";

  nixpkgs = {
    inherit overlays;
  };

  systemd = {
    # https://github.com/NixOS/nixpkgs/blob/8e5e5a6add04c7f1e38e76f59ada6732947f1e55/nixos/doc/manual/release-notes/rl-2411.section.md?plain=1#L69-L76
    enableStrictShellChecks = true;
  };

  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/config/shells-environment.nix
  # The final definition will be put on /etc/set-environment
  # And you can custom it with /etc/profile.local and/or /etc/bashrc.local
  environment.variables = {
    DO_NOT_TRACK = "1";
    EDITOR = pkgs.helix.meta.mainProgram;
    SYSTEMD_EDITOR = pkgs.helix.meta.mainProgram;
  };

  # Skip eager /etc/bashrc bash-completion loading (~13ms in bash, ~28ms in login brush).
  # Interactive user shells load bash-completion lazily on first Tab via Home Manager.
  programs.bash.completion.enable = false;

  # Disable graphical and desktop assets by default on common base.
  # Desktop configurations re-enable fontconfig in ./desktop/font.nix
  # and XDG assets in ./desktop/default.nix.
  fonts.fontconfig.enable = lib.mkDefault false;
  xdg = {
    autostart.enable = lib.mkDefault false;
    icons.enable = lib.mkDefault false;
    sounds.enable = lib.mkDefault false;
  };

  # Skip local man pages and NixOS docs: building them is slow, lookups now
  # mostly go through LLMs, and Linux man-pages maintenance stopped in 2026-12
  # (https://lwn.net/ml/all/ay2sbs7hA4yy04_x@devuan/).
  # Set man.enable = false explicitly too because man-db.nix checks
  # documentation.man.enable instead of documentation.enable.
  documentation = {
    enable = false;
    doc.enable = false;
    info.enable = false;
    man.enable = false;
    nixos.enable = false;
  };

  # Support modern terminal definitions (e.g. xterm-ghostty, kitty, foot) globally for SSH clients
  environment.enableAllTerminfo = true;

  # List packages installed in system profile. To search, run:
  # $ nix search wget
  environment.systemPackages = (
    with pkgs;
    [
      vim # Do not forget to add an editor to edit configuration.nix! The Nano editor is also installed by default.
      helix
      micro

      wget
      curl
      git
      bat
      less
      jq
      eza
      tree
      coreutils
      findutils
      diffutils
      procps
      fd
      fzf
      ripgrep
      dig
      dysk
      dust
      bottom
      pik

      local.leaf-markdown-viewer
      local.mddog
      local.p
    ]
  );

  ## systemd-resolved (Modern, not supported by CUPS)
  # - Check the behavior with `resolvectl status`
  # - https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/system/boot/resolved.nix
  # - https://wiki.archlinux.org/title/Systemd-resolved
  # Use mkDefault to allow specialized environments (like WSL2) to opt-out
  # or avoid conflicts with their own network management.
  services.resolved = {
    enable = lib.mkDefault true;

    # - https://github.com/systemd/systemd/pull/40133
    # - https://www.freedesktop.org/software/systemd/man/latest/resolved.conf.html
    settings.Resolve = {
      LLMNR = false;
      DNSStubListener = false;
      MulticastDNS = lib.mkDefault false;
    };
  };

  # Some programs need SUID wrappers, can be configured further or are
  # started in user sessions.
  # programs.mtr.enable = true;

  # List services that you want to enable:

  # Pin OpenSSH 10.7 ahead of nixpkgs-unstable for ssh-mldsa87-p384 support
  # without overriding pkgs.openssh globally.
  programs.ssh.package = pkgs.pinned.openssh_10_7;

  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/networking/ssh/sshd.nix
  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/doc/manual/configuration/ssh.section.md
  services.openssh = {
    enable = lib.mkDefault true;
    package = pkgs.pinned.openssh_10_7;
    # Keep port 22 closed by default; hosts opt in via openFirewall or extraInputRules.
    openFirewall = lib.mkDefault false;
    # Serve and accept only ML-DSA hybrid keys to avoid standalone 256-bit ECC auth.
    # Keep mldsa44-ed25519 alongside mldsa87-p384 during the rollout to avoid lockout;
    # drop mldsa44-ed25519 once all hosts serve and pin mldsa87-p384 keys.
    hostKeys = [
      {
        path = "/etc/ssh/ssh_host_mldsa87_p384_key";
        type = "mldsa87-p384";
      }
      {
        path = "/etc/ssh/ssh_host_mldsa44_ed25519_key";
        type = "mldsa44-ed25519";
      }
    ];
    settings = {
      PasswordAuthentication = false;
      PermitRootLogin = "no";
      PubkeyAcceptedAlgorithms = "ssh-mldsa87-p384,ssh-mldsa44-ed25519";
      # Remove classical and non-ML-KEM KEX from OpenSSH defaults instead of pinning
      # a single algorithm name, so future ML-KEM upgrades apply automatically while
      # `system.checks` below fails closed if a non-ML-KEM default ever appears.
      KexAlgorithms = [
        "-curve25519-*"
        "ecdh-sha2-*"
        "diffie-hellman-*"
        "sntrup*"
      ];
    };
  };

  # Verify at build/apply time that the rendered sshd_config resolves to a non-empty
  # list containing only ML-KEM key exchange algorithms.
  system.checks = lib.mkIf config.services.openssh.enable [
    (pkgs.runCommandLocal "check-sshd-pqc-kex"
      {
        nativeBuildInputs = [
          config.services.openssh.package
          pkgs.gnugrep
          pkgs.gnused
        ];
      }
      ''
        set -euo pipefail
        ssh-keygen -q -t mldsa87-p384 -N "" -f ./host_key
        {
          printf 'HostKey %s/host_key\n' "$PWD"
          grep -v '^HostKey ' ${config.environment.etc."ssh/sshd_config".source}
        } > ./sshd_config
        kex=$(sshd -T -f ./sshd_config | sed -n 's/^kexalgorithms //Ip')
        if [ -z "$kex" ]; then
          printf 'check-sshd-pqc-kex: resolved KexAlgorithms is empty\n' >&2
          exit 1
        fi
        IFS=, read -ra algos <<< "$kex"
        for algo in "''${algos[@]}"; do
          if ! printf '%s\n' "$algo" | grep -Eq '^mlkem[0-9]+'; then
            printf 'check-sshd-pqc-kex: unexpected non-ML-KEM KEX "%s" (resolved: %s)\n' "$algo" "$kex" >&2
            exit 1
          fi
        done
        touch "$out"
      ''
    )
  ];

  # Standalone local-only CrowdSec setup replacing fail2ban.
  # Keep default SSH scenario threshold (capacity: 5) and ban duration (4h)
  # instead of lowering them: fail2ban counted multiple log lines from a single
  # failed SSH attempt (such as an invalid user), consuming roughly 4 retries
  # at once and causing false bans. CrowdSec uses structured parsing so duplicate
  # hits per attempt are less likely, and capacity 5 leaves room for one extra
  # hit if it still happens.
  services.crowdsec = {
    enable = lib.mkDefault true;
    hub = {
      # Do not use crowdsecurity/linux because it pulls in
      # crowdsecurity/whitelist-good-actors (LAN and Tailscale ranges).
      # Keep LAN and Tailscale traffic in scope for lateral-movement defense.
      collections = [ "crowdsecurity/sshd" ];
      # Required to extract program/message fields from journalctl syslog events.
      parsers = [ "crowdsecurity/syslog-logs" ];
    };
    settings = {
      acquisitions = [
        {
          source = "journalctl";
          journalctl_filter = [ "_SYSTEMD_UNIT=sshd.service" ];
          labels = {
            type = "syslog";
          };
        }
      ];
      config.api.server = {
        enable = true;
        # Avoid the default 127.0.0.1:8080 port commonly used by local apps.
        listen_uri = "127.0.0.1:8089";
        # Disable CAPI and Console integration for local-only detection.
        online_client.credentials_path = null;
      };
      console.enrollKeyFile = null;
    };
  };

  services.crowdsec-firewall-bouncer = {
    enable = config.services.crowdsec.enable;
    createRulesets = true;
    registerBouncer.enable = true;
    settings = {
      mode = "nftables";
      api_url = "http://${config.services.crowdsec.settings.config.api.server.listen_uri}";
    };
  };

  # Work around until NixOS/nixpkgs#600829 is merged: reloading nftables
  # recreates the crowdsec tables empty, and PartOf= does not propagate reload.
  systemd.services.nftables.serviceConfig.ExecReload =
    lib.mkIf config.services.crowdsec-firewall-bouncer.enable
      (
        lib.mkAfter [
          "+${lib.getExe' pkgs.systemd "systemctl"} try-restart --no-block crowdsec-firewall-bouncer.service"
        ]
      );

  # Use nftables as the default firewall backend so extraInputRules works consistently.
  networking.nftables.enable = true;

  # Open ports in the firewall.
  # networking.firewall.allowedTCPPorts = [ ... ];
  # networking.firewall.allowedUDPPorts = [ ... ];
  # Or disable the firewall altogether.
  # networking.firewall.enable = false;

  # programs.nix-ld.enable = false;

  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/security/sudo-rs.nix
  security.sudo-rs.enable = true;

  # Replace the legacy Perl user activation script with Rust-based userborn.
  # Keeps `users.mutableUsers = true` (default) so imperative `useradd` still works.
  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/system/userborn.nix
  services.userborn.enable = true;
}

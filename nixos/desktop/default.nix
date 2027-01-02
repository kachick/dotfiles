{
  config,
  pkgs,
  lib,
  ...
}:

let
  firefoxLangpackJa = lib.importJSON ../../config/firefox/langpack-ja.json;
  firefoxLangpackJaXpi =
    assert lib.assertMsg (firefoxLangpackJa.version == pkgs.firefox.version)
      "config/firefox/langpack-ja.json version (${firefoxLangpackJa.version}) does not match pkgs.firefox.version (${pkgs.firefox.version}); run `nix run .#sync-firefox-langpack`";
    pkgs.fetchurl {
      url = "https://releases.mozilla.org/pub/firefox/releases/${firefoxLangpackJa.version}/linux-x86_64/xpi/ja.xpi";
      hash = firefoxLangpackJa.hash;
    };
in
{
  imports = [
    ./avatar.nix
    ./font.nix
    ./gdm.nix
    ./kanata.nix
    ./kmscon.nix
  ];

  xdg = {
    autostart.enable = true;
    icons.enable = true;
    sounds.enable = true;
  };

  hardware.bluetooth.enable = true; # enables support for Bluetooth
  hardware.bluetooth.powerOnBoot = true; # powers up the default Bluetooth controller on boot

  # Avoid conflicting since using pipewire for enabling sound.
  services.pulseaudio.enable = false;
  security.rtkit.enable = true;
  services.pipewire = {
    enable = true;
    alsa.enable = true;
    alsa.support32Bit = true;
    pulse.enable = true;
    # If you want to use JACK applications, uncomment this
    #jack.enable = true;

    # use the example session manager (no others are packaged yet so this is enabled by default,
    # no need to redefine it in your config for now)
    #media-session.enable = true;
  };

  # GH-1255 for NVMe SSD
  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/hardware/iosched.nix
  hardware.block.defaultScheduler = "kyber";

  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/x11/xserver.nix
  services = {
    # Don't use other DM like SDDM, LightDM, lemurs for now. They don't start GNOME for now... (AFAIK)
    # And when I was using KDE, GDM only worked, SDDM didn't work
    # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/display-managers/gdm.nix
    displayManager.gdm.enable = true;
    # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/x11/display-managers/lightdm.nix
    # displayManager.lightdm.enable = false;

    desktopManager.gnome = {
      enable = true;
      # https://github.com/NixOS/nixpkgs/issues/114514
      extraGSettingsOverridePackages = [ pkgs.mutter ];
    };

    xserver = {
      enable = true;

      # Configure keymap in X11
      xkb = {
        layout = "us,jp"; # multiple specifier is available
        variant = "";
      };

      # Make it possible to use `localectl list-keymaps`. See https://github.com/NixOS/nixpkgs/issues/19629
      exportConfiguration = true;

      excludePackages = [ pkgs.xterm ];
    };
  };

  services.udev.packages = with pkgs; [
    gnome-settings-daemon
    sane-airscan
  ];

  # Enable PC/SC for smart card / YubiKey PIV (CCID) access.
  # Avoid `programs.yubikey-manager.enable` until NixOS/nixpkgs#598472 drops the
  # deprecated `yubikey-personalization` udev dependency (NixOS/nixpkgs#414651);
  # systemd's built-in uaccess rules already cover FIDO2 devices.
  services.pcscd.enable = true;

  # Use yubikey-agent as the sole SSH agent on desktops for hardware-backed
  # post-quantum SSH login and Git signing.
  services.yubikey-agent.enable = true;

  # Prevent the NixOS ssh module from injecting x11-ssh-askpass into GUI sessions.
  programs.ssh.enableAskPassword = false;

  programs = {
    # https://github.com/nix-community/home-manager/blob/release-26.11/modules/misc/dconf.nix#L62-L65
    dconf.enable = true;

    nautilus-open-any-terminal = {
      enable = true;
      terminal = "ghostty";
    };

    coolercontrol.enable = true;
  };

  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/programs/wireshark.nix
  # Wireshark is still the best tool for my use case, as other modern tools like Sniffnet didn't satisfy my needs.
  programs.wireshark = {
    enable = true;
    package = pkgs.wireshark; # default is wireshark-cli(tshark)
  };

  environment.gnome.excludePackages = with pkgs; [
    gnome-tour
    gnome-connections
    epiphany # web browser
    geary # email reader
    evince # document viewer
    gnome-calendar
    gnome-music # does not support flac by defaults
    gnome-terminal # Appears with "Open In Terminal" in Nautilus even after removed. ref: https://github.com/NixOS/nixpkgs/blob/56b033fe4f9da755b1872466f24b32df7cfc229e/pkgs/by-name/gn/gnome-terminal/package.nix#L65
    gnome-console # Newer and better than gnome-terminal, however I don't have reasons to have this than ghostty
    orca # screen reader; pulls in speech-dispatcher and large voice data
  ];

  # Graphical desktops enable speech-dispatcher by default. Disable it when not
  # using a screen reader or system TTS to avoid large voice data (such as mbrola-voices).
  services.speechd.enable = false;

  # Use oo7 instead of gnome-keyring so GNOME and future COSMIC sessions share
  # one desktop-neutral Secret Service daemon with systemd-creds (TPM2) unlock.
  services.oo7.enable = true;

  services.gnome = {
    gnome-keyring.enable = false;

    # Disabling SSH_AUTH_SOCK by gcr-ssh-agent so yubikey-agent stays the sole agent.
    # Keep explicit false because the GNOME desktop module defaults this to true.
    gcr-ssh-agent.enable = false;

    # I disables GOA since nixos-25.11(GNOME 49.1) because of GOA is broken on Nautilus: https://gitlab.gnome.org/GNOME/gnome-build-meta/-/issues/960
    # Use rclone and the helpers for cloud storages
    #
    # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/desktops/gnome/gnome-online-accounts.nix
    gnome-online-accounts.enable = false;
  };

  # Enable touchpad support (enabled default in most desktopManager).
  services.libinput = {
    enable = true;
    mouse.naturalScrolling = true;
    touchpad.naturalScrolling = true;
  };

  services.dbus.packages = [
    config.i18n.inputMethod.package
    # Provide org.gnome.keyring.SystemPrompter for pinentry-gnome3 used by yubikey-agent,
    # since both gnome-keyring and gnupg.agent are disabled.
    pkgs.gcr_3
  ];

  services.blueman.enable = true;

  # You can use the Web UI via http://localhost:631/admin/
  # See also CUPS, Avahi and systemd-resolved section
  # AFAIK, require CUPS even if using "IPP Everywhere"
  # Prefer driverless printing (IPP Everywhere) over proprietary driver packages like epson-escpr2
  # because wrapper filters often break or produce distorted multi-page output across updates.
  # See nixos/desktop/PRINTING.md for setup and troubleshooting
  services.printing.enable = true;

  ## Avahi (Classic, supported by CUPS)
  # - https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/networking/avahi-daemon.nix
  # - https://wiki.archlinux.org/title/Avahi
  #
  # If you faced to any troubles around this context, Also see following issues
  # - https://github.com/NixOS/nixpkgs/issues/118628
  # - https://github.com/NixOS/nixpkgs/issues/412777
  # - https://github.com/NixOS/nixpkgs/issues/291108
  # I don't know how to use both in NixOS likely https://wiki.archlinux.org/index.php?title=CUPS&diff=prev&oldid=806890
  services.avahi = {
    # Enable auto detect for wireless printers. CUPS does not support systemd-resolved
    # - https://github.com/apple/cups/issues/5452
    # - https://github.com/OpenPrinting/libcups/issues/81
    enable = true; # If enabled, you should care the conflict with systemd-resolved

    settings.publish = {
      # repocheck: allow-unused-mkdefault: allow external host configs to override
      disable-publishing = lib.mkDefault false;
      # Keep address publishing so LAN peers can resolve `hostname.local` over SSH,
      # while avoiding unnecessary workstation record broadcasts.
      # repocheck: allow-unused-mkdefault: allow external host configs to override
      publish-addresses = lib.mkDefault true;
      publish-workstation = false;
    };

    # I don't know how to realize enabling DNS-SD but disable mDNS: https://wiki.archlinux.org/index.php?title=CUPS&diff=prev&oldid=806890
    # Check the log with `journalctl -u systemd-resolved -u avahi-daemon -r`
    # I prefer systemd-resolved for mDNS use, because of enabling on Avahi makes much flaky resolutions
    # You can test it with: `avahi-resolve-host-name hostname.local` if enabled
    #
    # TODO: Stalls when finding wireless printer ("Unable to locate printer ...")
    # 1. Sleeping Wi-Fi devices drop mDNS multicast queries until unicast packets (ping/ARP) wake them.
    # 2. Both avahi-daemon and systemd-resolved bind UDP 5353 concurrently; unicast mDNS responses (QU)
    #    can get misrouted, causing 5s getaddrinfo timeouts in systemd-resolved.
    # 3. Dual-stack IPv6 AAAA timeouts and link-local fe80:: (missing scope ID) trigger CUPS ipp backend retry loops.
    # If discovery remains unstable, consider unifying mDNS onto `services.avahi.nssmdns4 = true;` with
    # `services.resolved.settings.Resolve.MulticastDNS = "off";`, or using a static IP for printer device URI.

    nssmdns4 = false;
    nssmdns6 = false;
  };

  # Enable mDNS(hostname.local). Use resolve mode to avoid conflict with Avahi responder.
  # Use priority 900 so desktop overrides configuration.nix's mkDefault (1000) while
  # allowing external host configs to override with normal priority (100).
  services.resolved.settings.Resolve.MulticastDNS = lib.mkOverride 900 "resolve";

  # Avahi module has openFirewall, but resolved module does not have it
  # repocheck: allow-unused-mkdefault: allow external host configs to override
  networking.firewall.allowedUDPPorts = lib.mkDefault [ 5353 ];

  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/networking/networkmanager.nix
  networking.networkmanager = {
    enable = true;

    # Wi-Fi powersave drops mDNS multicast queries on idle devices.
    # It seems to operate even when plugged into AC power.
    # Note: If battery drains too fast on laptops, disabling this might be a factor.
    wifi.powersave = false;

    dns = "systemd-resolved";
    # 1 means 'resolve' (resolve only, no announcement)
    # See https://networkmanager.dev/docs/api/latest/nm-settings-nmcli.html
    connectionConfig."connection.mdns" = 1;

    # TIPS: If you are debugging, dmesg with ctime/iso will display incorrect timestamp
    # Then `journalctl --dmesg --output=short-iso --since='1 hour ago' --follow` might be useful
  };

  # Didn't use podman NixOS module on nixos-24.05. It worked under rootful mode and conflict with rootless podman in several socket based tools (e.g. podman-tui, act).
  # I may reconsider to use the latest NixOS module now, however current home-manager based setup seems working for me. It is also useful on WSL2 and Lima
  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/virtualisation/containers.nix
  virtualisation.containers = {
    enable = true;
    policy = lib.importJSON ../../config/containers/policy.json;
  };

  # If adding unstable packages here, you should also add it into home-manager/linux-ci.nix
  environment.systemPackages =
    (with pkgs; [
      # https://github.com/NixOS/nixpkgs/issues/33282
      xdg-user-dirs

      cyme
      lshw
      pciutils # `lspci`
      usbutils # `lsusb` to get IDs
      smartmontools # `sudo smartctl -a /dev/nvme0n1`
      nvme-cli # `sudo nvme id-ctrl /dev/nvme0n1`
      local.luks-vault # `vault` mini-TUI/CLI for LUKS2 container files
      local.loopboot-usb # `sudo loopboot-usb init --device /dev/sdX --iso-size 16G --shared --unmount`
      local.rclone-ui # `rcui` GUI for rclone & S3 (also ships launcher@rclone.org GNOME extension)
      local.clipring # `clipring` clipboard manager (also ships clipring@kachick.dev GNOME bridge extension)

      # - Don't use `buildFHSEnv` even through want to apply LSP smart. See GH-809
      # - We can't trust any nixpkgs' channel for zed-editor package. Both stable and unstable are flaky.
      #   See nix workflow for the dedicated building.
      zed-editor

      gdm-settings

      ghostty

      alacritty

      mission-center

      # Add LSP global for zed-editor. Prefer external package for helix
      vscode-langservers-extracted

      evtest # To debug keyremapper as GH-786
      psmisc # e.g. `fuser -v /dev/input/event17` when want to know event17 is grabbed by which process

      # Expose mozc_tool in /run/current-system/sw/lib/mozc/mozc_tool for manual GUI configuration.
      # ibus-mozc already depends on mozc, so this adds zero extra closure size.
      mozc

      gnome-tweaks # Maintained by GNOME org: https://gitlab.gnome.org/GNOME/gnome-tweaks
      dconf-editor

      # Install one of PDF reader to enable PDF thumbnails on nautilus.
      # It should have `share/thumbnailers/`
      # See https://github.com/NixOS/nixpkgs/issues/200714#issuecomment-1318003798 and https://github.com/NixOS/nixpkgs/issues/275046 for details
      papers # PDF reader. Successor of evince. Slow, but the default in GNOME 49.

      gnome-epub-thumbnailer

      loupe # image viewer

      contrast # Check two color contrast. Also using as a color-picker

      # Clipboard
      #
      # Don't use clipcat, copyq for wayland problem
      # Dont' use cliphist for electron problem: https://www.reddit.com/r/NixOS/comments/1d57zbj/problem_with_cliphist_and_electron_apps/
      # Don't use clipse it made flickers on GNOME
      #
      # History is managed by local.clipring (GNOME bridge + COSMIC Wayland data-control).
      #
      # Don't use `wl-clipboard-rs`, it doesn't work on GNOME.
      #   - "Error: A required Wayland protocol (zwlr_data_control_manager_v1 version 2) is not supported by the compositor"
      #   - https://github.com/YaLTeR/wl-clipboard-rs/issues/8#issuecomment-2396212342
      wl-clipboard # `wl-copy` and `wl-paste`

      # Use unstable to wait https://github.com/CramBL/mdns-scanner/issues/88
      mdns-scanner
    ])
    ++ (with pkgs.gnomeExtensions; [
      appindicator
      dash-to-dock
      lock-keys-2
    ]);

  # https://askubuntu.com/a/88947
  #
  # Don't add unstable or long or waiting(interactive) CLI here such as warp-cli.
  # A bad example warp-cli, the first execution requires agreement for their policy with y/n interactive mode.\
  # It blocks the starting GNOME with black screen with white and frozen cursor after login via GDM.
  # See GH-1110 for details
  # Consider to use xdg.autostart home-manager module instead
  #
  # environment.etc."gdm/PostLogin/Default".source = lib.getExe (
  #   pkgs.writeShellApplication {
  #   }
  # );

  environment.variables = {
    # Avoid absolute path for $EDITOR and $VISUAL to make applying easy new package with current $PATH.
    VISUAL = "${pkgs.zed-editor.meta.mainProgram} --wait";
  };

  environment.sessionVariables = {
    MOZ_ENABLE_WAYLAND = "1";
    NIXOS_OZONE_WL = "1";

    # Avoiding hidden or unstable mouse cursors when using Alacritty on Wayland
    #
    # https://github.com/NixOS/nixpkgs/issues/22652
    # https://github.com/alacritty/alacritty/issues/6703#issuecomment-2222503206
    XCURSOR_THEME = "Adwaita";

    __HM_SESS_VARS_SOURCED = ""; # Workaround for GH-755 and GH-890
  };

  # https://github.com/NixOS/nixpkgs/issues/33282#issuecomment-523572259
  environment.etc."xdg/user-dirs.defaults".text = ''
    DESKTOP=Desktop
    DOCUMENTS=Documents
    DOWNLOAD=Downloads
    MUSIC=Music
    PICTURES=Pictures
    PUBLICSHARE=Public
    TEMPLATES=Templates
    VIDEOS=Videos
  '';

  # Require add-on for built-in Japanese translations and multiple containers. It is a disadvantage than Chrome
  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/programs/firefox.nix
  programs.firefox = {
    enable = true;
    # Bundle ja.xpi locally via fetchurl instead of `languagePacks = [ "ja" ]`,
    # because nixpkgs's languagePacks points ExtensionSettings at an HTTPS URL
    # that fails offline and misses first launch on fresh profiles (such as the Live ISO).
    # en-US is already built into pkgs.firefox.
    policies = {
      AIControls = {
        SidebarChatbot = {
          Value = "blocked";
          Locked = false;
        };
      };
      ExtensionSettings = {
        "langpack-ja@firefox.mozilla.org" = {
          installation_mode = "normal_installed";
          install_url = "file://${firefoxLangpackJaXpi}";
        };
        # Default extensions installed online on first launch while allowing manual removal and auto-updates.
        # uBlock Origin
        "uBlock0@raymondhill.net" = {
          installation_mode = "normal_installed";
          install_url = "https://addons.mozilla.org/firefox/downloads/latest/ublock-origin/latest.xpi";
        };
        # Bitwarden Password Manager
        "{446900e4-71c2-419f-a6a7-df9c091e268b}" = {
          installation_mode = "normal_installed";
          install_url = "https://addons.mozilla.org/firefox/downloads/latest/bitwarden-password-manager/latest.xpi";
        };
        # Qwacky (https://github.com/Lanshuns/Qwacky)
        "qwacky@store-v1.0.1" = {
          installation_mode = "normal_installed";
          install_url = "https://addons.mozilla.org/firefox/downloads/latest/qwacky/latest.xpi";
        };
        # TWP - Translate Web Pages
        "{036a55b4-5e72-4d05-a06c-cba2dfcc134a}" = {
          installation_mode = "normal_installed";
          install_url = "https://addons.mozilla.org/firefox/downloads/latest/traduzir-paginas-web/latest.xpi";
        };
        # Firefox Multi-Account Containers
        "@testpilot-containers" = {
          installation_mode = "normal_installed";
          install_url = "https://addons.mozilla.org/firefox/downloads/latest/multi-account-containers/latest.xpi";
        };
      };
      # Keep Status = "default" so user changes and Firefox Sync override these defaults.
      Preferences = {
        "sidebar.revamp" = {
          Value = false;
          Status = "default";
        };
        "sidebar.verticalTabs" = {
          Value = false;
          Status = "default";
        };
      };
      # Set at policy level so Japanese UI still applies when a legacy ~/.mozilla/firefox
      # profile overrides Home Manager's ~/.config/mozilla/firefox/default/user.js.
      RequestedLocales = [ "ja" ];
      SearchEngines = {
        Default = "Google";
      };
    };
  };

  i18n = {
    # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/i18n/input-method/ibus.nix
    inputMethod = {
      enable = true;
      # Don't use fcitx5. It always made systemd-coredump. See GH-1114
      type = "ibus";

      # mozc and ibus config files will be put on `$XDG_CONFIG_HOME/mozc`
      ibus.engines = with pkgs.ibus-engines; [ mozc ];
    };
  };

  # Workaround for https://discourse.nixos.org/t/unsetting-gtk-im-module-environment-variable/49331/
  # TODO: Update this config or comment when updating to nixos-26.05 and https://github.com/NixOS/nixpkgs/pull/384689 was closed.
  environment.variables = {
    GTK_IM_MODULE = lib.mkForce ""; # Make better experience in FireFox even if QT_IM_MODULE cannot be updated
    QT_IM_MODULE = lib.mkForce ""; # FIXME: Did not work even through applied in /etc/set-environment, and cannot be override in home-manager systemd module.
  };

  services.cockpit = {
    enable = true;
    # NixOS/nixpkgs#453337: allow websocket connections from localhost and 127.0.0.1
    allowed-origins = [
      "https://localhost:9090"
      "https://127.0.0.1:9090"
    ];
  };

  # Alternative candidates: headscale
  # WHY NOT extraUpFlags = [ "--ssh" ]?
  # - Standard OpenSSH with explicit ed25519 keys covers current requirements.
  # - Avoids expanding the attack surface for control-plane SSH bypass vulnerabilities
  #   such as TS-2026-014 (https://tailscale.com/security-bulletins#ts-2026-014).
  services.tailscale = {
    enable = true;
  };

  # Workaround for NixOS/nixpkgs#570148: tailscaled-set only uses
  # wantedBy = [ "tailscaled.service" ] without RemainAfterExit, so
  # nixos-rebuild switch skips it when tailscaled itself is unchanged.
  systemd.services.tailscaled-set = lib.mkIf (config.services.tailscale.extraSetFlags != [ ]) {
    wantedBy = [ "multi-user.target" ];
    serviceConfig.RemainAfterExit = true;
  };

  # Workaround for Tailscale MagicDNS with systemd-resolved when DNSStubListener is disabled.
  #
  # WHY this is needed:
  # When `services.resolved.settings.Resolve.DNSStubListener = false;`, Tailscale assumes
  # systemd-resolved is not acting as the local DNS server because 127.0.0.53 is missing.
  # As a result, Tailscale skips D-Bus registration to systemd-resolved and falls back to
  # overwriting /etc/resolv.conf directly. However, NixOS nsswitch resolves names via
  # systemd-resolved (nss-resolve), so Tailscale's /etc/resolv.conf edits are ignored.
  #
  # WHEN to remove:
  # If `DNSStubListener` is ever restored to `true` (systemd's default), Tailscale will
  # automatically register MagicDNS via D-Bus on its own, making this unit unnecessary.
  systemd.services.tailscale-resolved = {
    description = "Register Tailscale MagicDNS to systemd-resolved";
    after = [ "tailscaled.service" ];
    wants = [ "tailscaled.service" ];
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      Restart = "on-failure";
      RestartSec = "5s";
      ExecStart = "${lib.getExe pkgs.local.nixos-helper} tailscale-resolved --tailscale ${lib.getExe config.services.tailscale.package} --resolvectl ${pkgs.systemd}/bin/resolvectl";
    };
  };

  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/config/xdg/terminal-exec.nix
  # https://gitlab.gnome.org/GNOME/glib/-/issues/338
  #
  # NOTE:
  #   This section actually generating /etc/xdg/xdg-terminals.list, however ~/.config/xdg-terminals.list will be preferred if exists.
  xdg.terminal-exec = {
    enable = true;
    # https://gitlab.gnome.org/GNOME/gnome-shell/-/issues/5276
    settings = {
      default = [
        "com.mitchellh.ghostty.desktop"
        "Alacritty.desktop"
      ];
    };
  };
}

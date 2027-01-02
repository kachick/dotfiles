{
  config,
  lib,
  pkgs,
  ...
}:

let
  # It should be ordered with IME support.
  plainTextEditor = [
    "org.gnome.TextEditor.desktop"
  ]
  ++ codeEditor;

  codeEditor = [
    "dev.zed.Zed.desktop"
    "code.desktop"
    "Helix.desktop"
  ];

  webBrowser = [
    "google-chrome.desktop"
    "firefox.desktop"
  ];

  # I prefer using a PDF reader over an PDF editor, which I use infrequently. Native readers like Papers are also heavier than browsers.
  # This list is not the same as the `webBrowser` list. The order matters; Firefox is preferred for its speed.
  pdfReader = [
    "firefox.desktop"
    # Chrome is heavy when open large PDF files
    "google-chrome.desktop"

    "org.gnome.Papers.desktop"
  ];

  terminalEmulator = [
    "com.mitchellh.ghostty.desktop"
    "Alacritty.desktop"
  ];

  # Loupe is faster than browsers to open images, and can simply edit
  imageViewer = [
    # https://gitlab.gnome.org/GNOME/loupe/-/blob/47.2/data/meson.build#L54
    "org.gnome.Loupe.desktop"
  ]
  ++ webBrowser;
in
{
  imports = [
    ./cosmic.nix
    ./gnome.nix
    ./terminal.nix
  ];

  xdg = {
    # How to get the mimetype: `xdg-mime query filetype path`
    #
    # https://github.com/nix-community/home-manager/blob/release-26.11/modules/misc/xdg/mime-apps.nix - different of  https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/config/xdg/mime.nix
    mimeApps = rec {
      enable = true;
      # Don't use `xdg-settings set default-web-browser`.
      # https://github.com/nix-community/home-manager/issues/96#issuecomment-343650659 is old. Using both made errors such as https://github.com/kachick/dotfiles/pull/1038#discussion_r1910360832
      # So use only xdg.mimeApps
      associations.added =
        (lib.genAttrs [
          "text/plain"
          "text/markdown"
          "application/x-cue"
        ] (lib.const plainTextEditor))

        //

          (lib.genAttrs [
            "application/x-shellscript"
            "text/x-nix" # *.nix is handled as text/plain for now
            "application/x-nix"
            "text/rust"
            "text/x-go"
            "application/x-go"
            "text/javascript"
            "text/x-typescript" # *.ts is handled as text/vnd.trolltech.linguist for now. See https://stackoverflow.com/questions/14230396/ts-files-always-get-recognized-as-text-vnd-trolltech-linguist-and-never-as-vide
            "text/x-ruby"
            "application/x-ruby"
            "text/json"
            "application/json"
            "text/x-yaml"
            "text/x-toml"
            "text/x-perl"
            "text/x-python"
            "text/x-c"
            "text/x-c++"
            "text/x-makefile"
            "application/xml"
          ] (lib.const codeEditor))

        //

          (lib.genAttrs [
            "text/html"
            "x-scheme-handler/http"
            "x-scheme-handler/https"
            "x-scheme-handler/about"
            "x-scheme-handler/unknown"
          ] (lib.const webBrowser))

        //

          (lib.genAttrs [
            "application/pdf"
          ] (lib.const pdfReader))

        //

          (lib.genAttrs [
            "application/x-terminal-emulator"
            "x-scheme-handler/terminal"
          ] (lib.const terminalEmulator))

        //

          (lib.genAttrs [
            # Supported mime-types: https://gitlab.gnome.org/GNOME/loupe/-/blob/47.2/data/meson.build

            "image/jpeg"
            "image/png"
            "image/gif"
            "image/webp"
            "image/tiff"
            "image/bmp"
            "image/vnd.microsoft.icon"
            "image/svg+xml"
            "image/svg+xml-compressed"
          ] (lib.const imageViewer));

      defaultApplications = associations.added;
    };
  };

  # NixOS desktop modules enable services.yubikey-agent as SSH_AUTH_SOCK.
  services.ssh-agent.enable = false;

  services.tailscale-systray = {
    enable = true;
  };

  # Runs on graphical-session.target so both GNOME (via clipring@kachick.dev bridge)
  # and future COSMIC sessions (via Wayland data-control with COSMIC_DATA_CONTROL_ENABLED=1)
  # share one clipboard daemon.
  systemd.user.services.clipring = {
    Unit = {
      Description = "Clipring clipboard history daemon";
      PartOf = [ "graphical-session.target" ];
      After = [ "graphical-session.target" ];
    };
    Service = {
      ExecStart = "${lib.getExe pkgs.local.clipring} daemon";
      Restart = "on-failure";
      RestartSec = 2;
    };
    Install = {
      WantedBy = [ "graphical-session.target" ];
    };
  };

  # xdg.userDirs creates GUI folders like ~/Desktop and ~/Music.
  # Keep this in desktop.nix because CUI environments (VPS, containers) do not need them.
  #
  # xdg-user-dirs NixOS module does not work or is not enough for me to keep English dirs even in Japanese locale.
  # Check your `~/.config/user-dirs.dirs` if you faced any trouble
  # https://github.com/nix-community/home-manager/blob/release-26.11/modules/misc/xdg/user-dirs.nix
  xdg.userDirs = {
    enable = true;
    createDirectories = true;
  };

  # Intentionally avoiding to use Home Manager module (https://github.com/nix-community/home-manager/pull/5455)
  # for keeping sharable config in Windows and other non-Nix environments.
  # Zed is now available on Windows and supports JSONC, so keeping the raw config file is beneficial for schema validation and comments.
  xdg.writableConfigFile."zed/settings.json".source = ../config/zed/settings.jsonc;

  # mozc_tool can be run with `/run/current-system/sw/lib/mozc/mozc_tool --mode=config_dialog` on NixOS
  # Alternatively, it can also be launched via desktop entry: `gtk-launch ibus-setup-mozc-jp`
  #
  # See https://github.com/google/mozc/blob/master/docs/configurations.md for details
  xdg.configFile."mozc/ibus_config.textproto".source = ../config/mozc/ibus_config.textproto;
  xdg.writableConfigFile."mozc/config1.db".source =
    "${pkgs.local.mozc-config}/share/mozc-config/config1.db";

  # Preparation for home.activation
  xdg.dataFile."containers/podman-desktop/configuration/.keep".text = "";

  home = {
    # Putting files into xdg.userDirs.templates enables new file menu on Nautilus
    # https://askubuntu.com/a/209669
    file."Templates/blank.md".text = "";

    activation = {
      reloadMozcConfig = lib.hm.dag.entryAfter [ "syncWritableConfig" ] ''
        if [ -z "''${DRY_RUN:-}" ]; then
          ${lib.getExe pkgs.local.mozc-config} reload --if-running
        fi
      '';

      # GH-1228: Disable podman-desktop Telemetry.
      # podman-desktop does not provide CLI configurable features likely ENV
      # ref: https://github.com/podman-desktop/podman-desktop/blob/db85f0197406b42dc8a0bd8ef5661e8c19c30e80/.devcontainer/.parent/Containerfile#L36-L38
      disablePodmanDesktopTelemetry =
        let
          configPath = "${config.xdg.dataHome}/containers/podman-desktop/configuration/settings.json";
        in
        config.lib.dag.entryAfter [ "writeBoundary" ] ''
          if [[ -z "''${DRY_RUN:-}" ]]; then
            if [[ -s '${configPath}' ]]; then
              tmpFile="$(mktemp '${configPath}.XXXXXX')"
              if ${lib.getExe pkgs.jq} '. "telemetry.check" = true | . "telemetry.enabled" = false' '${configPath}' > "$tmpFile"; then
                mv "$tmpFile" '${configPath}'
              else
                rm --force "$tmpFile"
                exit 1
              fi
            else
              printf '%s\n' '{"telemetry.enabled": false, "telemetry.check": true}' > '${configPath}'
            fi
          fi
        '';
    };

    packages = with pkgs; [
      # How to get the installed font names
      # fontconfig by nix: `fc-list : family style`
      fontconfig # `fc-list`, `fc-cache`

      local.ibus-engine-selector
      local.mozc-config
      # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/pkgs/by-name/iw/iw/package.nix
      iw # replacement of wireless-tools(iwconfig)
    ];

    shellAliases = {
      # https://github.com/NixOS/nixpkgs/pull/344193
      "zed" = "zeditor";
    };
  };
}

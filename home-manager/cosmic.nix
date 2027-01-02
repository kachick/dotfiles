{
  lib,
  pkgs,
  ...
}:

let
  # Desktop-specific MIME overrides for COSMIC (`$XDG_CONFIG_HOME/cosmic-mimeapps.list`)
  # take precedence over the shared `mimeapps.list` while leaving GNOME defaults intact.
  cosmicMimeApps =
    let
      fileManager = [
        "com.system76.CosmicFiles.desktop"
        "org.gnome.Nautilus.desktop"
      ];
      # Prefer GNOME Text Editor until COSMIC Edit IME wobble is fixed.
      plainTextEditor = [
        "org.gnome.TextEditor.desktop"
        "com.system76.CosmicEdit.desktop"
        "dev.zed.Zed.desktop"
        "code.desktop"
        "Helix.desktop"
      ];
      imageViewer = [
        "com.system76.CosmicViewer.desktop"
        "org.gnome.Loupe.desktop"
        "google-chrome.desktop"
        "firefox.desktop"
      ];
      pdfReader = [
        "firefox.desktop"
        "google-chrome.desktop"
        "com.system76.CosmicReader.desktop"
        "org.gnome.Papers.desktop"
      ];
      entries = {
        "inode/directory" = fileManager;
      }
      // (lib.genAttrs [
        "text/plain"
        "text/markdown"
        "application/x-cue"
      ] (lib.const plainTextEditor))
      // {
        "application/pdf" = pdfReader;
      }
      // (lib.genAttrs [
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
      lines = lib.concatStringsSep "\n" (
        lib.mapAttrsToList (mime: apps: "${mime}=${lib.concatStringsSep ";" apps};") entries
      );
    in
    ''
      [Default Applications]
      ${lines}
    '';
in
{
  xdg = {
    configFile."cosmic-mimeapps.list".text = cosmicMimeApps;

    # COSMIC reads RON files under `~/.config/cosmic/` and edits them from COSMIC Settings.
    # Keep them writable so GUI changes work without Nix store permission errors.
    writableConfigFile = {
      # Enable auto-tiling by default (pop-shell style).
      "cosmic/com.system76.CosmicComp/v1/autotile".source = pkgs.writeText "cosmic-autotile" ''
        true
      '';

      # Hide the accessibility applet (`com.system76.CosmicAppletA11y`) from the top panel;
      # all accessibility features stay off and remain reachable in COSMIC Settings if needed.
      # Group status tray + keyboard layout before a separator and COSMIC built-ins.
      "cosmic/com.system76.CosmicPanel.Panel/v1/plugins_wings".source =
        pkgs.writeText "cosmic-panel-plugins-wings" ''
          Some(([
              "com.system76.CosmicPanelWorkspacesButton",
              "com.system76.CosmicPanelAppButton",
          ], [
              "com.system76.CosmicAppletStatusArea",
              "com.system76.CosmicAppletInputSources",
              "dev.kachick.CosmicPanelSpacer1",
              "com.system76.CosmicAppletTiling",
              "com.system76.CosmicAppletAudio",
              "com.system76.CosmicAppletBluetooth",
              "com.system76.CosmicAppletNetwork",
              "com.system76.CosmicAppletBattery",
              "com.system76.CosmicAppletNotifications",
              "com.system76.CosmicAppletPower",
          ]))
        '';

      # Keep dock margin and width fixed on maximize toggles to avoid visual wobble.
      "cosmic/com.system76.CosmicPanel.Dock/v1/keep_style_on_maximize".source =
        pkgs.writeText "cosmic-dock-keep-style-on-maximize" ''
          true
        '';

      # Pin GNOME Text Editor instead of COSMIC Edit on the dock because COSMIC Edit
      # wobbles during IME input, while keeping COSMIC Edit installed.
      "cosmic/com.system76.CosmicAppList/v1/favorites".source =
        pkgs.writeText "cosmic-app-list-favorites" ''
          [
              "google-chrome",
              "com.system76.CosmicFiles",
              "org.gnome.TextEditor",
              "com.mitchellh.ghostty",
              "com.system76.CosmicSettings",
          ]
        '';

      # Match GNOME XKB layout and options (us,jp with Caps disabled and RAlt lv3).
      "cosmic/com.system76.CosmicComp/v1/xkb_config".source = pkgs.writeText "cosmic-xkb-config" ''
        (
            rules: "",
            model: "",
            layout: "us,jp",
            variant: "",
            options: Some("caps:none,lv3:ralt_switch"),
            repeat_delay: 600,
            repeat_rate: 25,
        )
      '';

      # Match GNOME mouse natural scrolling and pointer speed (slider ~80 in COSMIC Settings).
      "cosmic/com.system76.CosmicComp/v1/input_default".source = pkgs.writeText "cosmic-input-default" ''
        (
            state: Enabled,
            acceleration: Some((
                profile: Some(Adaptive),
                speed: 0.32,
            )),
            scroll_config: Some((
                method: None,
                natural_scroll: Some(true),
                scroll_button: None,
                scroll_factor: None,
            )),
        )
      '';

      # Match GNOME touchpad natural scrolling and tap-to-click.
      "cosmic/com.system76.CosmicComp/v1/input_touchpad".source =
        pkgs.writeText "cosmic-input-touchpad" ''
          (
              state: Enabled,
              click_method: Some(Clickfinger),
              disable_while_typing: Some(true),
              scroll_config: Some((
                  method: None,
                  natural_scroll: Some(true),
                  scroll_button: None,
                  scroll_factor: None,
              )),
              tap_config: Some((
                  enabled: true,
                  button_map: Some(LeftRightMiddle),
                  drag: true,
                  drag_lock: false,
              )),
          )
        '';

      # Override COSMIC's default `cosmic-term` system action with Ghostty.
      "cosmic/com.system76.CosmicSettings.Shortcuts/v1/system_actions".source =
        pkgs.writeText "cosmic-system-actions" ''
          {
              Terminal: "${pkgs.ghostty.meta.mainProgram}",
          }
        '';

      # Only migrate custom bindings missing from COSMIC's defaults (Super+Q, Super+1..9,
      # Super+M, Super+T, Super+Ctrl+j/k/Up/Down are already COSMIC defaults).
      # Super+D uses a temporary Wayland helper until upstream implements native ShowDesktop;
      # replace with the built-in action once https://github.com/pop-os/cosmic-comp/issues/1504 lands.
      "cosmic/com.system76.CosmicSettings.Shortcuts/v1/custom".source =
        pkgs.writeText "cosmic-custom-shortcuts" ''
          {
              (
                  modifiers: [Alt],
                  key: "space",
              ): System(Launcher),
              (
                  modifiers: [Super],
                  key: "d",
                  description: Some("Show desktop"),
              ): Spawn("${lib.getExe pkgs.local.cosmic-show-desktop}"),
              (
                  modifiers: [Super],
                  key: "i",
              ): System(InputSourceSwitch),
              (
                  modifiers: [Super],
                  key: "v",
                  description: Some("Clipring"),
              ): Spawn("${lib.getExe pkgs.local.clipring} popup"),
          }
        '';

      # Keep fcitx5 hotkeys empty so Mozc handles Henkan/Muhenkan/Zenkaku_Hankaku
      # directly via `config1.db` (toggling orange A / あ), while COSMIC handles
      # `Super+I` XKB layout switching (`us` <-> `jp`).
      "fcitx5/config".source = pkgs.writeText "fcitx5-config" ''
        [Hotkey/TriggerKeys]

        [Hotkey/ActivateKeys]

        [Hotkey/DeactivateKeys]
      '';

      # Keep Mozc always active on a single group so Direct mode shows Mozc's
      # orange `A` icon instead of a monochrome `en` keyboard label, while
      # following COSMIC's active XKB layout (`us` or `jp`).
      "fcitx5/profile".source = pkgs.writeText "fcitx5-profile" ''
        [Groups/0]
        Name=Default
        Default Layout=
        DefaultIM=mozc

        [Groups/0/Items/0]
        Name=mozc
        Layout=

        [GroupOrder]
        0=Default
      '';

      # Match GNOME's `active_on_launch: False` so ASCII input works on startup.
      "fcitx5/conf/mozc.conf".source = pkgs.writeText "fcitx5-mozc-conf" ''
        InitialMode=Direct
      '';
    };
  };
}

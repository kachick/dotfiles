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

  mkCosmicFont =
    name: family:
    pkgs.writeText name ''
      (
          family: "${family}",
          weight: Normal,
          stretch: Normal,
          style: Normal,
      )
    '';

  cosmicInterfaceFont = mkCosmicFont "cosmic-theme-font" "IBM Plex Sans JP";
  cosmicMonoFont = mkCosmicFont "cosmic-theme-mono-font" "PlemolJP Console NF";

  # COSMIC 1.12 stores fonts per theme under `v2/{font,mono_font}` rather than `CosmicTk`.
  # Default Open Sans / Noto Sans Mono lack CJK glyphs and fall back to Noto Sans CJK
  # (sometimes KR/SC forms). Set both Theme and Builder for Dark and Light so appearance
  # edits and mode switches keep these fonts without managing full theme palettes.
  #
  # Leave built-in theme bundle selection (such as Universe Green Light) to COSMIC Settings:
  # activating a bundle unpacks ~500 lines of palette/background keys across ~30 files and
  # has no CLI or single-name config key yet (https://github.com/pop-os/cosmic-settings/issues/1767).
  cosmicThemeFonts = lib.mergeAttrsList (
    map
      (themeDir: {
        "cosmic/${themeDir}/v2/font".source = cosmicInterfaceFont;
        "cosmic/${themeDir}/v2/mono_font".source = cosmicMonoFont;
      })
      [
        "com.system76.CosmicTheme.Dark"
        "com.system76.CosmicTheme.Dark.Builder"
        "com.system76.CosmicTheme.Light"
        "com.system76.CosmicTheme.Light.Builder"
      ]
  );

  # Use amber (#C68B2C) for the Light mode active window border instead of the
  # low-contrast default accent. Use an Srgb tuple rather than a hex string
  # because `Theme::window_hint` expects `Option<Srgb>` while `ThemeBuilder`
  # accepts both formats.
  cosmicLightWindowHint = pkgs.writeText "cosmic-light-window-hint" ''
    Some((
        red: 0.776,
        green: 0.545,
        blue: 0.173,
    ))
  '';

  # Check upstream cosmic-icons and cosmic-theme-bundles at build time so the
  # build fails if COSMIC renames or changes its default icon theme.
  cosmicDefaultIconTheme = "Cosmic";
  cosmicIconThemeFile = pkgs.runCommand "cosmic-icon-theme" { } ''
    if [ ! -f "${pkgs.cosmic-icons}/share/icons/${cosmicDefaultIconTheme}/index.theme" ]; then
      echo "Upstream cosmic-icons no longer ships ${cosmicDefaultIconTheme}; review home-manager/cosmic.nix" >&2
      exit 1
    fi
    if ! grep --fixed-strings --quiet -- 'icon_theme: "${cosmicDefaultIconTheme}",' \
      "${pkgs.cosmic-theme-bundles}/share/cosmic/com.system76.CosmicThemeBundle.cosmic-light.Theme/v2/base"; then
      echo "Upstream cosmic-light default icon_theme changed from ${cosmicDefaultIconTheme}; review home-manager/cosmic.nix" >&2
      exit 1
    fi
    printf '"%s"' "${cosmicDefaultIconTheme}" > "$out"
  '';
in
{
  xdg = {
    configFile."cosmic-mimeapps.list".text = cosmicMimeApps;

    # COSMIC reads RON files under `~/.config/cosmic/` and edits them from COSMIC Settings.
    # Keep them writable so GUI changes work without Nix store permission errors.
    writableConfigFile = cosmicThemeFonts // {
      "cosmic/com.system76.CosmicTheme.Light/v2/window_hint".source = cosmicLightWindowHint;
      "cosmic/com.system76.CosmicTheme.Light.Builder/v2/window_hint".source = cosmicLightWindowHint;

      # Enable auto-tiling by default (pop-shell style).
      "cosmic/com.system76.CosmicComp/v1/autotile".source = pkgs.writeText "cosmic-autotile" ''
        true
      '';

      # Keep the default COSMIC icon set on both Light and Dark modes (and Theme
      # Builder) so color bundles like Universe Green do not switch icons to
      # symbolic sets.
      "cosmic/com.system76.CosmicTheme.Light/v2/icon_theme".source = cosmicIconThemeFile;
      "cosmic/com.system76.CosmicTheme.Light.Builder/v2/icon_theme".source = cosmicIconThemeFile;
      "cosmic/com.system76.CosmicTheme.Dark/v2/icon_theme".source = cosmicIconThemeFile;
      "cosmic/com.system76.CosmicTheme.Dark.Builder/v2/icon_theme".source = cosmicIconThemeFile;

      # Hide the accessibility applet (`com.system76.CosmicAppletA11y`) and COSMIC's
      # input source applet (`com.system76.CosmicAppletInputSources`) from the top panel:
      # fcitx5 owns XKB layout switching via Wayland input-method, so COSMIC's layout
      # switcher gets reverted to fcitx5's active group on the next key press.
      "cosmic/com.system76.CosmicPanel.Panel/v1/plugins_wings".source =
        pkgs.writeText "cosmic-panel-plugins-wings" ''
          Some(([
              "com.system76.CosmicPanelWorkspacesButton",
              "com.system76.CosmicPanelAppButton",
          ], [
              "com.system76.CosmicAppletStatusArea",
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
      # Bare Super and Super+/ are disabled so accidental Super taps do not open the
      # launcher; use Alt+Space instead (matching GNOME's overlay-key / toggle-overview setup).
      # Super+I is disabled in COSMIC so its default Focus(In) binding does not hide
      # fcitx5's ANSI (us) <-> JIS (jp) group switch.
      "cosmic/com.system76.CosmicSettings.Shortcuts/v1/custom".source =
        pkgs.writeText "cosmic-custom-shortcuts" ''
          {
              (
                  modifiers: [Alt],
                  key: "space",
              ): System(Launcher),
              (
                  modifiers: [Super],
              ): Disable,
              (
                  modifiers: [Super],
                  key: "slash",
              ): Disable,
              (
                  modifiers: [Super],
                  key: "d",
                  description: Some("Show desktop"),
              ): Spawn("${lib.getExe pkgs.local.cosmic-show-desktop}"),
              (
                  modifiers: [Super],
                  key: "i",
              ): Disable,
              (
                  modifiers: [Super],
                  key: "v",
                  description: Some("Clipring"),
              ): Spawn("${lib.getExe pkgs.local.clipring} popup"),
          }
        '';

      # Fcitx5 hotkeys for COSMIC sessions. Matches kanata's tap-RAlt=Henkan / tap-LAlt=Muhenkan
      # so IME stays a 2-state toggle (keyboard <-> Mozc Hiragana) without an intermediate Direct mode.
      "fcitx5/config".source = pkgs.writeText "fcitx5-config" ''
        [Hotkey/TriggerKeys]
        0=Zenkaku_Hankaku

        [Hotkey/ActivateKeys]
        0=Henkan

        [Hotkey/DeactivateKeys]
        0=Muhenkan

        [Hotkey/EnumerateGroupForwardKeys]
        0=Super+I

        [Hotkey/EnumerateGroupBackwardKeys]
        0=Super+Shift+I
      '';

      # Mirror GNOME's ANSI/JIS input sources as fcitx5 groups. fcitx5 requires a valid
      # Default Layout and a keyboard-* base IM per group; omitting them makes fcitx5
      # discard the profile and fall back to a single keyboard-us group.
      "fcitx5/profile".source = pkgs.writeText "fcitx5-profile" ''
        [Groups/0]
        Name=ANSI
        Default Layout=us
        DefaultIM=mozc

        [Groups/0/Items/0]
        Name=keyboard-us
        Layout=

        [Groups/0/Items/1]
        Name=mozc
        Layout=

        [Groups/1]
        Name=JIS
        Default Layout=jp
        DefaultIM=mozc

        [Groups/1/Items/0]
        Name=keyboard-jp
        Layout=

        [Groups/1/Items/1]
        Name=mozc
        Layout=

        [GroupOrder]
        0=ANSI
        1=JIS
      '';

      # Start Mozc in Hiragana mode on COSMIC because fcitx5 handles ASCII input via
      # keyboard-us / keyboard-jp when inactive, skipping Mozc's Direct (A) state.
      "fcitx5/conf/mozc.conf".source = pkgs.writeText "fcitx5-mozc-conf" ''
        InitialMode=Hiragana
      '';
    };
  };

  # Turn off fcitx5 when opening a new Ghostty split, tab, or window on COSMIC.
  # Ghostty has no keybind action to control IME or run external commands, and
  # split panes stay in the same GTK window so fcitx5 keeps the previous state.
  programs.zsh.initContent = lib.mkOrder 1001 ''
    if [[ "''${TERM_PROGRAM:-}" == "ghostty" && "''${SHLVL:-0}" -eq 1 && "''${XDG_CURRENT_DESKTOP:-}" == "COSMIC" ]] && (( $+commands[fcitx5-remote] )); then
      fcitx5-remote --check -c &>/dev/null &!
    fi
  '';
}

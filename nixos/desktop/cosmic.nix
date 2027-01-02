{
  lib,
  pkgs,
  ...
}:

let
  # Pair fcitx5 + Mozc strictly with COSMIC while keeping NixOS i18n.inputMethod
  # on IBus for GNOME. NixOS only supports one system-wide i18n.inputMethod.type,
  # so fcitx5 runs as a COSMIC-only systemd user service instead.
  fcitx5Package = pkgs.qt6Packages.fcitx5-with-addons.override {
    addons = [ pkgs.fcitx5-mozc ];
  };
in
{
  services.desktopManager.cosmic.enable = true;

  # Pre-select COSMIC in GDM while keeping GNOME selectable from the login gear menu.
  # repocheck: allow-unused-mkdefault: allow tablet or fallback host configs to default to gnome
  services.displayManager.defaultSession = lib.mkDefault "cosmic";

  environment.cosmic.excludePackages = with pkgs; [
    # Ghostty is the shared default terminal across GNOME and COSMIC.
    cosmic-term
    # Match GNOME exclusion to avoid pulling speech-dispatcher and voice data.
    orca
  ];

  environment.systemPackages = [
    fcitx5Package
    pkgs.local.cosmic-panel-spacer
  ];

  environment.sessionVariables = {
    # Required by cosmic-comp to expose ext-data-control-v1 / zwlr-data-control-manager-v1
    # for clipring clipboard history. Ignored by GNOME.
    COSMIC_DATA_CONTROL_ENABLED = "1";
  };

  # Shadow nixpkgs's `/run/current-system/sw/etc/xdg/autostart/ibus-daemon.desktop`
  # (which only sets `NotShowIn=GNOME;KDE;`) at the system level so IBus does not
  # auto-start in COSMIC alongside fcitx5 and does not clutter COSMIC Settings'
  # user startup list. GNOME starts IBus via systemd and ignores XDG autostart.
  environment.etc."xdg/autostart/ibus-daemon.desktop".text = ''
    [Desktop Entry]
    Type=Application
    Name=IBus
    Hidden=true
  '';

  # Shadow fcitx5-with-addons's XDG autostart entry so only `fcitx5-cosmic.service`
  # starts fcitx5 in COSMIC (avoiding D-Bus name races and accidental startup on GNOME).
  environment.etc."xdg/autostart/org.fcitx.Fcitx5.desktop".text = ''
    [Desktop Entry]
    Type=Application
    Name=Fcitx 5
    Hidden=true
  '';

  # Launch fcitx5 only in COSMIC sessions and switch XMODIFIERS for XWayland apps
  # without affecting GNOME's IBus setup.
  systemd.user.services.fcitx5-cosmic = {
    description = "Fcitx5 input method for COSMIC";
    partOf = [ "cosmic-session.target" ];
    # Start after network tray services so fcitx5 tends to land on the right
    # edge of StatusArea next to CosmicAppletInputSources.
    after = [
      "cosmic-session.target"
      "tailscale-systray.service"
      "warp-taskbar.service"
    ];
    wantedBy = [ "cosmic-session.target" ];
    unitConfig = {
      ConditionEnvironment = "XDG_CURRENT_DESKTOP=COSMIC";
    };
    serviceConfig = {
      ExecStartPre = "${pkgs.dbus}/bin/dbus-update-activation-environment --systemd XMODIFIERS=@im=fcitx";
      ExecStart = "${lib.getExe fcitx5Package}";
      ExecStopPost = "-${pkgs.dbus}/bin/dbus-update-activation-environment --systemd XMODIFIERS=@im=ibus";
      Restart = "on-failure";
      RestartSec = 2;
    };
  };
}

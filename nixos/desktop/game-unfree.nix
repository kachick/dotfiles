{ pkgs, ... }:
{
  nixpkgs.allowedUnfreePackageNames = [
    "ludii-bin"
    "steam"
    "steam-unwrapped"
  ];

  environment.systemPackages = with pkgs; [
    local.ludii-bin

    (makeDesktopItem {
      name = "steam-gamescope";
      desktopName = "Steam (Gamescope)";
      comment = "Launch Steam inside Gamescope";
      icon = "steam";
      exec = "gamescope -- steam %U";
      categories = [
        "Network"
        "FileTransfer"
        "Game"
      ];
      # Match gamescope's Wayland app_id so GNOME Dash shows the Steam icon.
      startupWMClass = "gamescope";
      extraConfig = {
        PrefersNonDefaultGPU = "true";
      };
    })
  ];

  programs.steam = {
    enable = true;
    # Make gamescope available inside Steam's FHS environment as well as on the host.
    extraPackages = [ pkgs.gamescope ];
    # Tier B sandbox (FHS compatibility and accident prevention, not security isolation):
    # Redirect $HOME to keep Steam and game data out of real $HOME (~/.ssh, ~/repos, ~/.config) and /mnt.
    # buildFHSEnv still shares /run (including /run/user/$UID/bus), so untrusted code can escape via D-Bus.
    # Switch to Flatpak (with xdg-dbus-proxy) if real untrusted-code containment is required.
    package = pkgs.steam.override {
      extraPreBwrapCmds = ''
        steam_home="''${XDG_DATA_HOME:-$HOME/.local/share}/steam-home"
        mkdir -p "$steam_home"
        ignored+=(/home /mnt)
      '';
      extraBwrapArgs = [
        ''--bind "$steam_home" "$HOME"''
        ''--chdir "$HOME"''
      ];
    };
  };
}

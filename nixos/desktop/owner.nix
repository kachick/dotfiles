{
  lib,
  pkgs,
  ...
}:

let
  mkUser = import ./mkUser.nix { inherit lib; };
  username = "owner";
in
{
  users.users.${username} = mkUser {
    extraGroups = [
      "wheel" # Required by sudo
      "libvirtd" # GUI VM management
      "wireshark"
    ];

    openssh.authorizedKeys.keys = import ../../config/ssh/keys.nix;
  };

  home-manager.users.${username} = {
    imports = [
      ../../home-manager/kachick.nix
      ../../home-manager/nixos-desktop-set.nix
    ];
  };

  environment.systemPackages = [
    pkgs.local.doctor
  ];

  # Keep personal desktops on the same fail-closed mDNS setup without breaking
  # external hosts that inherit nixosModules.desktop and expect automatic `.local`
  # announcements. Avahi stays browse-only for wireless printer discovery, while
  # systemd-resolved handles per-connection announcements controlled by
  # NetworkManager (`doctor mdns allow` on trusted home LAN profiles).
  services.avahi.settings.publish = {
    disable-publishing = lib.mkForce true;
    publish-addresses = lib.mkForce false;
  };
  services.resolved.settings.Resolve.MulticastDNS = lib.mkForce true;

  # Linux tailscaled only accepts one operator username, not a group.
  # https://github.com/tailscale/tailscale/issues/17817
  services.tailscale.extraSetFlags = [ "--operator=${username}" ];
}

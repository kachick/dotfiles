{ pkgs, ... }:
let
  # Group system assets into one derivation so registering a single GC root under
  # /nix/var/nix/gcroots keeps both the files and tailscaled.service's store binary alive.
  systemBundle = pkgs.linkFarm "apply-system-bundle" [
    {
      name = "etc/containers/policy.json";
      path = ../../../../config/containers/policy.json;
    }
    {
      name = "etc/default/tailscaled";
      path = ../../../../config/tailscaled/defaults.conf;
    }
    {
      name = "etc/systemd/system/tailscaled.service";
      path = pkgs.local.tailscaled-service;
    }
  ];
in
pkgs.writeShellApplication {
  name = "apply-system";
  # - Required to remove `errexit` for `||` operator
  # Don't add `xtrace` here, it displays much long `export`. Add it in code if you want
  bashOptions = [
    "nounset"
    "pipefail"
  ];
  text = (builtins.readFile ./apply-system.bash) + ''
    mkdir --parents /nix/var/nix/gcroots
    ln --symbolic --force --no-dereference '${systemBundle}' /nix/var/nix/gcroots/apply-system
    mkdir --parents /etc/containers /etc/default /etc/systemd/system
    install --mode=0644 '${systemBundle}/etc/containers/policy.json' /etc/containers/policy.json
    install --mode=0644 '${systemBundle}/etc/default/tailscaled' /etc/default/tailscaled
    install --mode=0644 '${systemBundle}/etc/systemd/system/tailscaled.service' /etc/systemd/system/tailscaled.service
    systemctl enable tailscaled.service
  '';
  runtimeInputs = with pkgs; [
    coreutils # `uname`, `ln`, `mkdir`, `install`, `readlink`, `rm`
    glibc # `localedef`
  ];
  meta = {
    description = ''
      System level activation script for non NixOS Linux.
      Required to run with sudo. e.g. `sudoc nix run .#apply-system`
    '';
  };
}

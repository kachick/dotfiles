{
  lib,
  pkgs,
  nixpkgs ? null,
  ...
}:
{
  # https://github.com/nix-community/home-manager/blob/559856748982588a9eda6bfb668450ebcf006ccd/modules/targets/generic-linux.nix#L16
  targets.genericLinux = {
    enable = true;
    # Disable GPU wrappers (Mesa, LLVM) on headless/non-NixOS targets to avoid closure bloat
    gpu.enable = false;
  };

  # Non-NixOS distros (Ubuntu/Debian) ship GSSAPIAuthentication in /etc/ssh/ssh_config.
  # Use the Kerberos-enabled OpenSSH build instead of stripping read permissions from host /etc/ssh/ssh_config.
  programs.ssh.package = pkgs.pinned.opensshWithKerberos_10_7;

  # Pin the user-level `nixpkgs` flake registry to the already bundled nixpkgs store path
  # (shared with pkgs.local.p, so this adds no extra closure size) for offline nix commands.
  xdg.configFile."nix/registry.json" = lib.mkIf (nixpkgs != null) {
    text = builtins.toJSON {
      version = 2;
      flakes = [
        {
          exact = true;
          from = {
            id = "nixpkgs";
            type = "indirect";
          };
          to = {
            type = "path";
            path = nixpkgs.outPath;
          };
        }
      ];
    };
  };

  home = {
    sessionVariables = {
      # Make it possible to handle special terminfo such as "xterm-ghostty" in SSH remotes or lima guest VM with tiny filesize and setups. See GH-932
      #
      # - Don't set this in NixOS desktop. It has own value
      # - Don't include `pkgs.ANYTTY` to avoid the build and or download large package. Use `pkgs.ANYTTY.terminfo`
      TERMINFO_DIRS = "${pkgs.ghostty.terminfo}/share/terminfo";
    };
  };
}

{
  config,
  lib,
  pkgs,
  ...
}:

{
  # Don't add unfree packages like vscode here for using in containers

  imports = [
    ./helix.nix
    ./micro.nix
    ./vim.nix
  ];

  # Intentionally avoiding to use Home Manager module (https://github.com/nix-community/home-manager/pull/5455)
  # for keeping sharable config in Windows and other non-Nix environments.
  # Zed is now available on Windows and supports JSONC, so keeping the raw config file is beneficial for schema validation and comments.
  xdg.writableConfigFile."zed/settings.json".source = ../config/zed/settings.jsonc;

  xdg.writableConfigFile."dprint/dprint.jsonc".source = ../config/dprint/dprint.jsonc;

  xdg.writableConfigFile."fresh/config.json".source = ../config/fresh/config.jsonc;

  home = {
    packages = with pkgs; [
      # Keep editor tools here strictly minimal to keep disk usage small on non-development hosts like VPS.
      # General language servers belong in dev.nix.
      dprint
    ];

    # Seed pre-fetched global dprint npm plugins into the standard cache directory when missing
    # so offline environments (including the Live ISO) can format without changing
    # config/dprint/dprint.jsonc or locking the cache directory read-only.
    # Pass --no-preserve=mode so copied entries remain writable for `dprint clear-cache`.
    activation.seedDprintPluginCache = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
      dprint_seed_root="${pkgs.local.dprint-global-plugin-cache}"
      dprint_cache_root="${config.xdg.cacheHome}/dprint/cache"
      while IFS= read -r rel; do
        dest="$dprint_cache_root/$rel"
        if [ ! -e "$dest" ]; then
          run mkdir --parents "$(dirname "$dest")"
          run cp --recursive --no-preserve=mode "$dprint_seed_root/$rel" "$dest"
        fi
      done < "$dprint_seed_root/manifest.txt"
    '';

    sessionVariables = {
      # Do NOT set GIT_EDITOR, it overrides `core.editor` in git config
      # https://unix.stackexchange.com/questions/4859/visual-vs-editor-what-s-the-difference
      EDITOR = pkgs.helix.meta.mainProgram;
    };

    # Should have `root = true` in the file. - https://github.com/kachick/anylang-template/blob/45d7ef685ac4fd3836c3b32b8ce8fb45e909b771/.editorconfig#L1
    # Intentionally avoided to use https://github.com/nix-community/home-manager/blob/f58889c07efa8e1328fdf93dc1796ec2a5c47f38/modules/misc/editorconfig.nix
    file.".editorconfig".source =
      pkgs.fetchFromGitHub {
        owner = "kachick";
        repo = "anylang-template";
        rev = "45d7ef685ac4fd3836c3b32b8ce8fb45e909b771";
        sha256 = "sha256-F8xP4xCIS1ybvRm1xGB2USekGWKKxz0nokpY6gRxKBE=";
      }
      + "/.editorconfig";
  };
}

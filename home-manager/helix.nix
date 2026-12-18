{
  pkgs,
  ...
}:

{
  # Intentionally avoiding programs.helix (and its extraPackages wrapper):
  # - Writable config files let ad-hoc edits (such as testing another LSP binary or args)
  #   take effect right away with `:config-reload` without running home-manager switch.
  # - Plain TOML under config/helix/ can be shared directly with non-Nix hosts (including Windows).
  # - Keeping language servers in editor.nix or dev.nix shares them across all editors and CLI via PATH.
  home.packages = [
    pkgs.helix
  ];

  xdg = {
    writableConfigFile = {
      "helix/config.toml".source = ../config/helix/config.toml;
      "helix/languages.toml".source = ../config/helix/languages.toml;
      "helix/ignore".source = ../config/helix/ignore;
    };

    # Referenced by config/helix/languages.toml for global typos-lsp settings.
    configFile."typos/typos.toml".source = ../typos.toml;
  };
}

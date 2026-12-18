# Development Home Manager module for CLI tools and dev toolchains
# Inherits essential CLI/Server configurations and adds full dev toolchains.

{ pkgs, lib, ... }:
let
  # Pre-generate direnv bash hook at build time to avoid spawning direnv on every shell start.
  direnvBashHook = pkgs.runCommand "direnv-hook.bash" { } ''
    ${lib.getExe pkgs.direnv} hook bash > "$out"
  '';

  # Extract only nix/direnvrc so the full upstream iets source tree stays out of the closure.
  ietsDirenvrc = pkgs.runCommandLocal "iets-direnvrc" { } ''
    cp ${pkgs.iets.src}/nix/direnvrc "$out"
  '';

  # Pre-generate nushell autoload scripts at build time to avoid spawning starship/zoxide and racing writes on shell start.
  # Clear PATH when generating starship's script so it embeds its Nix store path instead of a PATH lookup.
  starshipNuInit = pkgs.runCommand "starship-init.nu" { } ''
    HOME="$TMPDIR" PATH="" ${lib.getExe pkgs.starship} init nu > "$out"
  '';

  zoxideNuInit = pkgs.runCommand "zoxide-init.nu" { } ''
    ${lib.getExe pkgs.zoxide} init nushell > "$out"
  '';
in
{
  imports = [
    ./essential.nix
    ./encryption.nix
    ./git.nix
    ./telemetry.nix
    ./plamo.nix
  ];

  home = {
    sessionVariables = {
      STACK_XDG = "https://github.com/commercialhaskell/stack/blob/72f0a1273dd1121740501a159988fc23df2fb362/doc/stack_root.md?plain=1#L7-L11";

      # Workaround to detect tailscale kyes
      # Setting this is not an ideal state. Because of this env ignores configs on $PWD
      # Reconsider to use trufflehog if core maintainers no longer review https://github.com/gitleaks/gitleaks/pull/1808
      BETTERLEAKS_CONFIG = "${../config/betterleaks/.betterleaks.toml}";

      # Workaround for rust-analyzer error: "ERROR can't load standard library, try installing `rust-src`"
      RUST_SRC_PATH = "${pkgs.rustPlatform.rustLibSrc}";
    };

    packages =
      (with pkgs; [
        local.leaf-markdown-viewer # leaf
        _7zz # `7zz` - 7zip. Command is not 7zip.

        jujutsu # `jj`
        direnv
        hexyl # hex viewer
        sad

        # Keybindigs: https://git.sr.ht/~bptato/chawan/tree/master/item/res/config.toml
        # Don't use unstable channels until resolving https://github.com/NixOS/nixpkgs/issues/483562
        chawan # `cha`

        pastel

        # How to get the installed font names
        # fontconfig by nix: `fc-list : family style`
        fontconfig # `fc-list`, `fc-cache`

        fastfetch # active replacement of neofetch

        # For healthy Nix life
        hydra-check
        nix-tree
        iets

        somo
        typos
        hyperfine
        riffdiff # `riff`
        gnumake
        shellcheck

        betterleaks
        nushell

        # For editors
        typos-lsp
        # Looks like required to enable gopls
        pinned.go_1_27
        # https://github.com/helix-editor/helix/blob/24.03/languages.toml#L578
        gopls
        # https://github.com/helix-editor/helix/blob/24.03/languages.toml#L132-L133
        golangci-lint-langserver
        typescript_7
        # https://github.com/helix-editor/helix/blob/24.03/languages.toml#L1478
        marksman
        mpls
        # https://github.com/helix-editor/helix/blob/24.03/languages.toml#L94
        vscode-langservers-extracted
        nixd
        rumdl
        systemd-lsp
        # Why not rust-analyzer? Rust toolchains depend heavily on project-local devShells,
        # so a global rust-analyzer is rarely useful outside repositories.
      ])
      ++ (with pkgs.local; [
        git-x
        todo
        task-completions
        walk
        envs
        ir
        bench_shells
        preview
        shuck
        conoha-cli
      ]);

    shellAliases = {
      "g" = "git";

      "gH" = "git show HEAD";

      # GH-897
      "ddis" = "direnv disallow";
    };
  };

  programs = {
    bash.initExtra = lib.mkMerge [
      ''
        source "${pkgs.local.posix_dev_functions}"
        bind -x '"\C-g": gx'
      ''
      # Run before starship (1520 in bash.nix) so direnv updates env vars before prompt rendering.
      (lib.mkOrder 1510 ''
        source "${direnvBashHook}"
      '')
      # Register Ctrl+G in flyline after flyline loads (1540 in bash.nix); readline bind -x above is ignored under flyline.
      (lib.mkOrder 1550 ''
        if [[ -n "''${FLYLINE_VERSION:-}" ]]; then
          flyline key bind Ctrl+g 'always=runBashCommand(gx)'
        fi
      '')
    ];

    zsh.initContent = lib.mkOrder 1001 ''
      source_sh "${pkgs.local.posix_dev_functions}"
      # Run actions through accept-line (like fzf-cd-widget) so precmd hooks update prompt, title, and direnv.
      git-x-menu-widget() {
        local target
        target="$(${lib.getExe pkgs.local.git-x} menu < /dev/tty)"
        local ret=$?
        if [[ -z "$target" ]]; then
          zle reset-prompt
          return $ret
        fi
        zle push-line
        if [[ "$target" == ":commit-from-history" ]]; then
          # Leading space keeps the helper call out of history via HIST_IGNORE_SPACE.
          BUFFER=" gx --commit-from-history"
        else
          BUFFER="builtin cd -- ''${(q)target}"
        fi
        zle accept-line
        ret=$?
        unset target
        zle reset-prompt
        return $ret
      }
      zle     -N            git-x-menu-widget
      bindkey -M emacs '^G' git-x-menu-widget
      bindkey -M vicmd '^G' git-x-menu-widget
      bindkey -M viins '^G' git-x-menu-widget
    '';

    # https://github.com/nix-community/home-manager/blob/release-26.11/modules/programs/direnv.nix
    direnv = {
      enable = true;

      # Sourced from a static build-time script above instead of Home Manager's runtime `eval "$(...)"`.
      enableBashIntegration = false;
      enableZshIntegration = true;

      config.global = {
        # https://github.com/direnv/direnv/issues/68#issuecomment-2054033048
        hide_env_diff = true;
      };

      # Keep nix-direnv enabled for `use nix`.
      # `use flake` is overridden by `direnv/lib/zz-iets.sh` below, which loads after
      # Home Manager's `direnv/lib/hm-nix-direnv.sh`.
      nix-direnv = {
        enable = true;
      };
    };
  };

  # No home-manager module exists https://github.com/nix-community/home-manager/issues/2890
  # TODO: Automate that needs to call `Install-Module -Name PSFzfHistory` first
  xdg.configFile."powershell/Microsoft.PowerShell_profile.ps1".source =
    ../config/powershell/Profile.ps1;

  # Don't use nushell Nix modules. Because of the interface and API is much unstable
  # I prefer to use stable home-manager channel. So nushell integration should be done manually
  #
  # Don't use `recursive` here. We can't expect any nushell changes for now
  xdg.configFile."nushell/env.nu".source = ../config/nushell/env.nu;
  xdg.configFile."nushell/config.nu".source = ../config/nushell/config.nu;
  xdg.configFile."nushell/unix_config.nu".source = ../config/nushell/unix_config.nu;
  xdg.dataFile."nushell/vendor/autoload/starship.nu".source = starshipNuInit;
  xdg.dataFile."nushell/vendor/autoload/zoxide.nu".source = zoxideNuInit;

  # Load after Home Manager's `direnv/lib/hm-nix-direnv.sh` instead of `programs.direnv.stdlib`
  # (direnv reads `direnvrc` before `lib/*.sh`), so `use flake` runs `iets print-dev-env` and
  # auto-watches evaluated files via `iets cache paths`.
  xdg.configFile."direnv/lib/zz-iets.sh".source = ietsDirenvrc;

  xdg.configFile."rumdl/rumdl.toml".source = ../config/rumdl/rumdl.toml;
  xdg.configFile."fastfetch/config.jsonc".source = ../config/fastfetch/config.jsonc;

  # Native Ruby extensions link via RPATH to /nix/store paths for libruby and C libraries.
  # User gem directories are outside Nix GC roots, so Ruby updates or dependency rebuilds plus GC break them with LoadError.
  # - Why only `extensions`: keeps pure-Ruby global installs (like `irb`) working without Nix gem packaging
  #   or `ruby.withPackages` (which drops Ruby 4.0 bundled gems from GEM_PATH).
  # - Why no global `BUNDLE_PATH`: default `bundle gem` `.gitignore` rules lack `vendor/bundle`;
  #   separate project gems per repo in `.envrc` via `direnv_layout_dir` instead.
  xdg.dataFile."gem/ruby/${baseNameOf pkgs.ruby_4_0.gemPath}/extensions".text = ''
    # Block global Ruby C-extension gems; they link via RPATH to /nix/store paths that Nix GC removes on updates or rebuilds.
    # Install only pure-Ruby gems globally, and separate project gems per repository with BUNDLE_PATH.
  '';
}

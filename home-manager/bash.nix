{
  config,
  lib,
  pkgs,
  ...
}:
let
  # Pre-generate bash init scripts at build time to avoid spawning starship and zoxide on every shell start.
  # Clear PATH when generating starship's script so it embeds its Nix store path instead of a PATH lookup.
  starshipBashInit = pkgs.runCommand "starship-init.bash" { } ''
    HOME="$TMPDIR" PATH="" ${lib.getExe pkgs.starship} init bash --print-full-init > "$out"
  '';

  # Override [shell].bash_indicator at build time so brush renders simply `brush` instead of `bash`
  # while keeping STARSHIP_SHELL="bash" for bash prompt escapes (`\[...\]`).
  starshipBrushConfig = pkgs.runCommand "starship-brush.toml" { } ''
    substitute "${../config/starship/starship.toml}" "$out" \
      --replace-fail "bash_indicator = 'bash'" "bash_indicator = 'brush'"
  '';

  # Pass starshipBrushConfig only to `starship prompt` calls instead of exporting STARSHIP_CONFIG,
  # so child shells (e.g. brush -> bash or zsh) keep the default config. Replace Home Manager's
  # default STARSHIP_CONFIG too while preserving explicit overrides (e.g. dev or adjust_to_linux_vt).
  starshipBrushInit = pkgs.runCommand "starship-init.brush.bash" { } ''
    cat > "$out" <<'EOF'
    _starship_brush_prompt() {
      if [[ -z "''${STARSHIP_CONFIG:-}" || "''${STARSHIP_CONFIG}" == '${config.programs.starship.configPath}' ]]; then
        STARSHIP_CONFIG='${starshipBrushConfig}' '${lib.getExe pkgs.starship}' prompt "$@"
      else
        '${lib.getExe pkgs.starship}' prompt "$@"
      fi
    }
    EOF
    substitute "${starshipBashInit}" "$TMPDIR/starship-init.brush.bash" \
      --replace-fail '$(${lib.getExe pkgs.starship} prompt ' '$(_starship_brush_prompt '
    cat "$TMPDIR/starship-init.brush.bash" >> "$out"
    bash -n "$out"
  '';

  zoxideBashInit = pkgs.runCommand "zoxide-init.bash" { } ''
    ${lib.getExe pkgs.zoxide} init bash > "$out"
  '';
in
{
  # Sourced from static build-time scripts below instead of Home Manager's runtime `eval "$(...)"`.
  programs.starship.enableBashIntegration = false;
  programs.zoxide.enableBashIntegration = false;
  programs.fzf.enableBashIntegration = false; # GH-1192: Don't enable fzf integrations, they make shell startup slower. Load only key-bindings if required.
  programs.zellij.enableBashIntegration = false; # Intentionally disabled for keeping stable bash

  # Used only in bash - https://unix.stackexchange.com/a/689403
  # https://github.com/nix-community/home-manager/blob/release-26.05/modules/programs/readline.nix
  programs.readline = {
    enable = true;
    variables = {
      # https://man.archlinux.org/man/readline.3#bell
      #   option: audible, visible, none
      # https://unix.stackexchange.com/questions/73672/how-to-turn-off-the-beep-only-in-bash-tab-complete
      # https://github.com/nix-community/home-manager/blob/0841242b94638fcd010f7f64e56b7b1cad50c697/modules/programs/readline.nix
      bell-style = "none";

      # https://wiki.archlinux.jp/index.php/Readline
      # https://man.archlinux.org/man/readline.3
      completion-ignore-case = true;
      colored-stats = true;
      colored-completion-prefix = true;
      visible-stats = true;
      show-mode-in-prompt = false;
      show-all-if-ambiguous = true;
      echo-control-characters = false;
    };
  };

  # https://github.com/nix-community/home-manager/blob/release-26.05/modules/programs/bash.nix
  programs.bash = {
    enable = true;

    # Keep the default as possible
    # #503 and https://superuser.com/a/583502 may help you.

    sessionVariables = {
      # Cannot dynamically get from program.readline and cannot use XDG style in home-manager
      # https://github.com/nix-community/home-manager/blob/0841242b94638fcd010f7f64e56b7b1cad50c697/modules/programs/readline.nix#L72
      INPUTRC = "${config.home.homeDirectory}/.inputrc";
    };

    shellOptions = [
      # Append to history file rather than replacing it.
      "histappend"

      # check the window size after each command and, if
      # necessary, update the values of LINES and COLUMNS.
      "checkwinsize"

      # Extended globbing.
      "extglob"
      "globstar"

      # Warn if closing shell with running jobs.
      "checkjobs"
    ];

    # Lazy-loaded below via `complete -D` when not already sourced (e.g. brush skips /etc/bashrc).
    # Eagerly parsing bash-completion (~3.8k lines) adds ~13ms in bash and ~28ms in brush.
    enableCompletion = false;

    historySize = 100000;
    historyFile = "${config.xdg.stateHome}/bash/history";
    historyFileSize = 4200000;
    historyControl = [
      "erasedups"
      "ignoredups"
      "ignorespace"
    ];
    # Bash matches HISTIGNORE patterns against the whole line, so list both bare commands and "cmd *" forms.
    historyIgnore = [
      "cd"
      "cd *"
      "pushd"
      "pushd *"
      "popd"
      "popd *"
      "z"
      "z *"
      "ls"
      "ls *"
      "ll"
      "ll *"
      "la"
      "la *"
      "rm"
      "rm *"
      "rmdir"
      "rmdir *"
      "git show"
      "git show *"
      "export"
      "export *"
      "exit"
    ];

    # For interactive shells. In .bashrc and after early return
    # https://github.com/nix-community/home-manager/blob/release-26.05/modules/programs/bash.nix#L271
    # And https://techracho.bpsinc.jp/hachi8833/2021_07_08/66396 may help to understand why .bashrc
    #
    # Extracting because embedded here requires complex escape with nix multiline.
    #
    # Don't put shell delegation code into early phase than interactive check such as profileExtra and bashrcExtra , it blocks applying home.file on NixOS. See GH-680 for details
    # There is no ideal option in home-manager bash module for realizing first entry of the interactive shell. https://github.com/nix-community/home-manager/blob/f463902a3f03e15af658e48bcc60b39188ddf734/modules/programs/bash.nix#L227-L240
    # However initExtra is still better option than profileExtra.
    initExtra = lib.mkMerge [
      # Run before other modules' default-priority initExtra (e.g. gpg-agent, dev.nix)
      # so delegated sessions exec zsh immediately without running bash-only setup.
      (lib.mkBefore (
        builtins.readFile ./delegate_to_zsh.bash
        + ''
          delegate_to_zsh "${lib.getExe pkgs.zsh}" "${lib.getExe' pkgs.procps "ps"}"
          unset -f delegate_to_zsh
        ''
      ))
      (
        ''
          # Lazy-load bash-completion on first <Tab> when not already loaded (e.g. brush skips /etc/bashrc).
          if [[ ! -v BASH_COMPLETION_VERSINFO ]] && shopt -q progcomp; then
            _lazy_bash_completion() {
              unset -f _lazy_bash_completion
              complete -r -D
              if [[ -r "${pkgs.bash-completion}/etc/profile.d/bash_completion.sh" ]]; then
                . "${pkgs.bash-completion}/etc/profile.d/bash_completion.sh"
              fi
              # Match NixOS /etc/bashrc by also loading legacy etc/bash_completion.d scripts
              # when /etc/bashrc was skipped (e.g. brush or non-NixOS hosts).
              local _had_nullglob=0 _p _m
              shopt -q nullglob && _had_nullglob=1
              shopt -s nullglob
              for _p in ''${NIX_PROFILES-}; do
                for _m in "$_p/etc/bash_completion.d/"*; do
                  if [[ -f "$_m" && -r "$_m" ]]; then
                    . "$_m"
                  fi
                done
              done
              (( _had_nullglob )) || shopt -u nullglob
              return 124
            }
            complete -D -F _lazy_bash_completion
          fi

          # Workaround for issues likely https://github.com/reubeno/brush/issues/380
          # Don't use the "command -v", it makes it much slower. (+50ms on bash). Prefer https://github.com/reubeno/brush/pull/531 instead
          if [[ -z "''${BRUSH_VERSION+this_shell_is_brush_not_the_bash}" ]]; then
          	# original fzf providing key-bindigns also makes some warnings in brush
          	source "${pkgs.fzf}/share/fzf/key-bindings.bash" # Don't load completions. It makes shell startup much slower
          fi

          # Disable `Ctrl + S(no output tty)`
          if [[ -t 0 ]]; then
            ${lib.getExe' pkgs.coreutils "stty"} stop undef
          fi

          source "${pkgs.local.posix_shared_functions}"

          # https://github.com/starship/starship/blob/0d98c4c0b7999f5a8bd6e7db68fd27b0696b3bef/docs/uk-UA/advanced-config/README.md#change-window-title
          # shellcheck disable=SC2034
          starship_precmd_user_func="set_win_title"

          # To prefer ISO 8601 format. See https://unix.stackexchange.com/questions/62316/why-is-there-no-euro-english-locale
          # And don't set this in home-manager's sessionVariables. It causes confusing behavior or bugs when using GNOME (or any other DE)
          export LC_TIME='en_DK.UTF-8'

          if [ 'linux' = "$TERM" ]; then
            adjust_to_linux_vt
          fi
        ''
        + builtins.readFile ./initExtra.bash
      )
      (lib.mkAfter ''
        # brush skips ~/.brushrc in login shells, and Home Manager's .bash_profile only sources ~/.bashrc.
        # https://brush.sh/how-tos/configuration/#which-files-are-read
        if [[ -n "''${BRUSH_VERSION+this_shell_is_brush_not_the_bash}" ]] && shopt -q login_shell && [[ -r ~/.brushrc ]]; then
          source ~/.brushrc
        fi
      '')
      # Keep order: ~/.brushrc (1500) -> direnv (1510 in dev.nix) -> starship (1520) -> zoxide (1530)
      # so direnv updates env vars before starship renders the prompt.
      (lib.mkOrder 1520 ''
        if [[ "$TERM" != "dumb" && "$TERM" != "linux" ]]; then
          if [[ -n "''${BRUSH_VERSION+this_shell_is_brush_not_the_bash}" ]]; then
            source "${starshipBrushInit}"
          else
            source "${starshipBashInit}"
          fi
        fi
      '')
      (lib.mkOrder 1530 ''
        source "${zoxideBashInit}"
      '')
    ];

    logoutExtra = ''
      # when leaving the console clear the screen to increase privacy

      if [ "$SHLVL" = 1 ]; then
        [ -x /usr/bin/clear_console ] && /usr/bin/clear_console -q
      fi
    '';
  };
}

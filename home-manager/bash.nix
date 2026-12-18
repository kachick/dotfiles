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

  flylineLib = "${pkgs.flyline}/lib/libflyline${pkgs.stdenv.hostPlatform.extensions.sharedLibrary}";
in
{
  # Sourced from static build-time scripts below instead of Home Manager's runtime `eval "$(...)"`.
  programs.starship.enableBashIntegration = false;
  programs.zoxide.enableBashIntegration = false;
  programs.fzf.enableBashIntegration = false; # GH-1192: Don't enable fzf integrations, they make shell startup slower. Load only key-bindings if required.
  programs.zellij.enableBashIntegration = false; # Intentionally disabled for keeping stable bash

  # Used only in bash - https://unix.stackexchange.com/a/689403
  # https://github.com/nix-community/home-manager/blob/release-26.11/modules/programs/readline.nix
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

  # https://github.com/nix-community/home-manager/blob/release-26.11/modules/programs/bash.nix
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
    # https://github.com/nix-community/home-manager/blob/release-26.11/modules/programs/bash.nix#L285
    # And https://techracho.bpsinc.jp/hachi8833/2021_07_08/66396 may help to understand why .bashrc
    initExtra = lib.mkMerge [
      # Reload Home Manager session variables in new terminal windows without logging out.
      # Home Manager guards hm-session-vars.sh with __HM_SESS_VARS_SOURCED, so new terminal windows
      # in graphical sessions keep old environment variables after switch:
      # - https://github.com/nix-community/home-manager/issues/1011
      # - https://github.com/nix-community/home-manager/issues/3100
      # - https://github.com/nix-community/home-manager/issues/8790
      #
      # Why SHLVL == 1:
      # Avoid running in subshells or scripts. This protects temporary exports and direnv.
      (lib.mkBefore ''
        if [[ "''${SHLVL:-0}" -eq 1 ]]; then
          unset __HM_SESS_VARS_SOURCED
          if [[ -f "/etc/profiles/per-user/$USER/etc/profile.d/hm-session-vars.sh" ]]; then
            . "/etc/profiles/per-user/$USER/etc/profile.d/hm-session-vars.sh"
          elif [[ -f "$HOME/.nix-profile/etc/profile.d/hm-session-vars.sh" ]]; then
            . "$HOME/.nix-profile/etc/profile.d/hm-session-vars.sh"
          fi
          # Deduplicate PATH entries added by re-sourcing hm-session-vars.sh.
          _dedup_path=""
          _old_ifs="$IFS"
          IFS=:
          for _dir in $PATH; do
            case ":$_dedup_path:" in
              *":$_dir:"*) ;;
              *) _dedup_path="''${_dedup_path:+$_dedup_path:}$_dir" ;;
            esac
          done
          IFS="$_old_ifs"
          PATH="$_dedup_path"
          unset _dedup_path _old_ifs _dir
        fi
      '')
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

          # Load fzf key-bindings when interactive widgets are available (flyline or brush).
          if [[ -n "''${BRUSH_VERSION+this_shell_is_brush_not_the_bash}" || ( -t 0 && "$TERM" != "dumb" && "$TERM" != "linux" ) ]]; then
            source "${pkgs.fzf}/share/fzf/key-bindings.bash"
          fi

          # Guard history against secrets via PROMPT_COMMAND (bash has no zshaddhistory hook).
          if [[ -z "''${BRUSH_VERSION+this_shell_is_brush_not_the_bash}" ]]; then
            _bash_update_last_histnum() {
              local entry rest
              entry="$(history 1)"
              if [[ -z "$entry" ]]; then
                _bash_last_checked_histnum=""
                return 0
              fi
              rest="''${entry#"''${entry%%[! ]*}"}"
              _bash_last_checked_histnum="''${rest%%[[:space:]]*}"
            }

            _bash_filter_history() {
              local -r rc=$?
              if [[ "''${_bash_history_seeded:-0}" -eq 0 ]]; then
                _bash_history_seeded=1
                _bash_update_last_histnum
                return "$rc"
              fi

              local entry rest num cmd
              entry="$(history 1)"
              [[ -n "$entry" ]] || return "$rc"

              rest="''${entry#"''${entry%%[! ]*}"}"
              num="''${rest%%[[:space:]]*}"
              if [[ -z "$num" || "$num" == "''${_bash_last_checked_histnum:-}" ]]; then
                return "$rc"
              fi

              cmd="''${rest#"$num"}"
              cmd="''${cmd#"''${cmd%%[! ]*}"}"
              if [[ -n "$cmd" ]] && ! '${lib.getExe pkgs.betterleaks}' stdin <<<"$cmd" >/dev/null 2>&1; then
                history -d "$num" 2>/dev/null || true
                _bash_update_last_histnum
              else
                _bash_last_checked_histnum="$num"
              fi

              return "$rc"
            }

            : "''${_bash_history_seeded:=0}"
            if [[ "''${PROMPT_COMMAND:-}" != *_bash_filter_history* ]]; then
              PROMPT_COMMAND="''${PROMPT_COMMAND:+''${PROMPT_COMMAND%;};}_bash_filter_history"
            fi
          fi

          # Disable `Ctrl + S(no output tty)`
          if [[ -t 0 ]]; then
            ${lib.getExe' pkgs.coreutils "stty"} stop undef
          fi

          source "${pkgs.local.posix_shared_functions}"
          source "${./terminal_title_functions.bash}"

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
      # Load flyline as the interactive line editor instead of readline (non-interactive shells and scripts stay pure GNU bash).
      # Why flyline over ble.sh or brush:
      # - ble.sh injects a large bash codebase into every interactive session.
      # - brush lacks zsh-level fuzzy history substring search; re-evaluate brush if that lands upstream.
      (lib.mkOrder 1540 ''
        if [[ -z "''${BRUSH_VERSION+this_shell_is_brush_not_the_bash}" && -t 0 && "$TERM" != "dumb" && "$TERM" != "linux" ]]; then
          if enable -f "${flylineLib}" flyline 2>/dev/null; then
            flyline mouse --mode disabled

            _flyline_rg_fzf() {
              "${lib.getExe pkgs.local.rg-fzf}" "$READLINE_LINE"
            }
            _flyline_fzf_cd() {
              local cmd
              cmd="$(__fzf_cd__)" && READLINE_LINE="$cmd" READLINE_POINT=''${#cmd}
            }

            # Flyline replaces readline, so bind TUI widgets via flyline's runBashCommand.
            # Keep Ctrl+R on flyline's built-in fuzzy history search.
            flyline key bind Ctrl+f 'always=runBashCommand(_flyline_rg_fzf)'
            flyline key bind Ctrl+t 'always=runBashCommand(fzf-file-widget)'
            flyline key bind Alt+c 'always=runBashCommand(_flyline_fzf_cd)+submitOrNewline'
          fi
        fi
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

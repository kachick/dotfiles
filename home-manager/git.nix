{
  config,
  pkgs,
  lib,
  ...
}:

# tig
#
# tig cannot be used as a standard UNIX filter tools, it prints with ncurses, not to STDOUT

let
  # NOTE: Don't use the home-manager module. Enabling it forces `programs.git.iniContent.pager.log` to be set, which makes it much slower in large repositories https://github.com/nix-community/home-manager/pull/5748
  riff = lib.getExe pkgs.riffdiff;
  git-x = lib.getExe pkgs.local.git-x;
  ghEditorDir = "${config.xdg.stateHome}/gh-editor";
in
{
  home.file."repos/.keep".text = "Put repositories here";

  # Helix fails when --working-dir does not exist, and /tmp is world-writable
  # (allowing other users to plant dprint/LSP configs). Keep a private empty directory.
  home.activation.ensureGhEditorDir = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
    run mkdir --parents "${ghEditorDir}"
    run chmod 0700 "${ghEditorDir}"
  '';

  # https://github.com/nix-community/home-manager/blob/release-26.11/modules/programs/git.nix
  # `xdg.configFile` will be respected: https://github.com/nix-community/home-manager/blob/295d90e22d557ccc3049dc92460b82f372cd3892/modules/programs/git.nix#L351-L352
  programs.git = {
    enable = true;

    # Global: "$HOME/.config/git/ignore"
    # Local:
    #  - ".git/info/exclude"
    #  - echo '*' > /repo/you-want-to-hide-this-cache-dir/.gitignore
    ignores = [
      "tmp/"
      "*.tmp"
      "log/"
      "*.log"
      "*.pid"
      "/dist/"

      # https://github.com/github/gitignore/pull/3651
      ".env"
      ".env.*"
      "!.env.example"

      # https://github.com/github/gitignore/blob/main/Global/Windows.gitignore
      "Thumbs.db*"

      # https://agents.md/#examples
      "AGENTS.md"
      "/.gemini/"

      # Editor
      "/.helix/"
      "/.zed/"
      "/.vscode/"

      # Nix
      ".direnv/"
      "/result" # Don't append trailing "/" because It is symlink

      # Major
      "node_modules/"
    ];

    # NOTE: `extraConfig` was renamed and restructured to `settings`: https://github.com/nix-community/home-manager/pull/8006
    settings = {
      gpg = {
        # GitHub Persistent Commit Signature Verification keeps past commits Verified after key rotation.
        # https://blog.github.com/changelog/2024-11-12-persistent-commit-signature-verification-now-in-public-preview/
        # https://github.com/kachick/times_kachick/issues/252
        format = "ssh";

        ssh = {
          allowedSignersFile = "${config.xdg.configHome}/git/allowed_signers";
        };
      };

      commit = {
        # https://stackoverflow.com/questions/10161198/is-there-a-way-to-autosign-commits-in-git-with-a-gpg-key
        gpgsign = true;
      };

      core = {
        # Helix considers git commit message 50/72 convention by default
        # https://github.com/helix-editor/helix/blob/24.03/languages.toml#L1569
        editor = pkgs.helix.meta.mainProgram;
        quotepath = false;

        # To avoid conflicting with markdown headers
        commentchar = ";";
      }
      // lib.optionalAttrs (config.programs.ssh.package != null) {
        # Use the configured OpenSSH package instead of nixpkgs git's hardcoded pkgs.openssh
        # so ssh_config options for newer algorithms work without rebuilding git.
        sshCommand = lib.getExe config.programs.ssh.package;
      };

      # Affect in rebase -i
      sequence = {
        editor = pkgs.helix.meta.mainProgram;
      };

      init = {
        defaultBranch = "main";
      };

      color = {
        ui = true;
      };

      grep = {
        lineNumber = true;
      };

      pull = {
        ff = "only";
      };

      # Not enabling `rerere.autoUpdate`. Reusing an old resolution should be reviewed before staging it.
      rerere = {
        enabled = true;
      };

      merge = {
        conflictStyle = "zdiff3";
      };

      rebase = {
        updateRefs = true;
      };

      worktree = {
        guessRemote = true;
        # Avoid absolute paths so worktrees keep working across user/dir moves and VM/container mounts.
        # Requires Git 2.48+ (`extensions.relativeWorktrees`).
        useRelativePaths = true;
      };

      branch = {
        # Candidates: https://github.com/git/git/blob/3c2a3fdc388747b9eaf4a4a4f2035c1c9ddb26d0/ref-filter.c#L902-L959
        # Append `-` prefix if you want to reverse the order: https://gfx.hatenablog.com/entry/2016/06/10/153747
        sort = "-committerdate";
      };

      log = {
        date = "iso-local";
      };

      # For `git log --patch`
      pager = {
        diff = riff;
        show = riff;
        # log = riff; # Don't set this. It makes it much slower in large repositories such as NixOS/nixpkgs
      };

      interactive = {
        diffFilter = "${riff} --color=on";
      };

      # Rewrite legacy SSH GitHub URLs to HTTPS so `programs.gh.gitCredentialHelper`
      # handles GitHub over TLS 1.3 ML-KEM + OAuth without needing a 256-bit ECC SSH key.
      url = {
        "https://github.com/" = {
          insteadOf = [
            "git@github.com:"
            "ssh://git@github.com/"
          ];
        };
      };

      git-x = {
        root = "~/repos";
      };

      # `git config --get-regexp ^alias` will show current aliases
      alias = {
        fixup = "commit --all --amend";
        all = "!${git-x} refresh && ${git-x} delete-merged-branches";
      };

      # Don't use home-manager hooks feature. It does not consider Git 2.54 introduced config based hooks yet
      # Config based hooks: https://github.blog/open-source/git/highlights-from-git-2-54/
      # Candidates: https://github.com/git/git/tree/v2.54.0/templates/hooks
      #
      # Why not hook managers like pre-commit or prek:
      # - Git 2.54 natively supports multi-hook dispatch and individual toggles (`hook.<name>.enabled=false`).
      # - Nix already manages and pins all required tool binaries.
      # - Frameworks like pre-commit pass working-tree file paths rather than git diffs or refs.
      #   They cannot directly inspect Git metadata, such as branch names or unified diffs with `--author` filtering.
      hook = {
        commit-msg-no-leaks = {
          event = "commit-msg";
          command = "${lib.getExe pkgs.local.betterleaks} fs";
        };

        commit-msg-no-typos = {
          event = "commit-msg";
          command = "${lib.getExe pkgs.typos} --config '${../typos.toml}' ";
        };

        # Split hooks so each check can be skipped individually with `hook.<name>.enabled=false`
        # instead of skipping everything with `--no-verify`.
        #
        # Usage:
        #   - Skip for a single push:
        #     git -c hook.pre-push-no-typos-in-commits.enabled=false push
        #   - Disable in a repository:
        #     git config set hook.pre-push-no-typos-in-commits.enabled false
        #   - Skip a single commit safely:
        #     See pkgs/by-name/gi/git-x/README.md
        pre-push-no-leaks = {
          event = "pre-push";
          command = "${git-x} hooks pre-push betterleaks";
        };

        pre-push-no-typos-in-commits = {
          event = "pre-push";
          command = "${git-x} hooks pre-push typos-commits";
        };

        pre-push-no-typos-in-branch = {
          event = "pre-push";
          command = "${git-x} hooks pre-push typos-branch";
        };
      };
    };
  };

  # If you encounter .config/gh/config.yml readonly permission errors, attempt after `rm -rf ~/.config/gh`
  # https://github.com/cli/cli/pull/5378#issuecomment-2252558180
  #
  # https://github.com/nix-community/home-manager/blob/release-26.11/modules/programs/gh.nix
  programs.gh = {
    enable = true;

    settings = {
      # Without this, gh prefer $VISUAL
      #
      # Point Helix to a private empty directory so language servers (like rumdl
      # or dprint) neither treat the current git repository as their workspace
      # nor read untrusted configs planted in world-writable /tmp.
      editor = "${pkgs.helix.meta.mainProgram} --working-dir ${ghEditorDir}";
    };

    gitCredentialHelper = {
      enable = true;

      hosts = [
        "https://github.com"
        "https://gist.github.com"
      ];
    };

    extensions = with pkgs.local; [
      gh-actions-lock
    ];
  };
}

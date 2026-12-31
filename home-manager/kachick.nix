{
  config,
  lib,
  pkgs,
  ...
}:

let
  email = "kachick1@gmail.com";
  signingKeys = import ../config/ssh/signing-keys.nix;
  sshPackage =
    if config.programs.ssh.package != null then
      config.programs.ssh.package
    else
      pkgs.pinned.openssh_10_7;

  # Pick the active hardware P-384 signing key from the running SSH agent so multiple
  # hardware tokens work interchangeably without changing git config.
  # Switch the filter to "ssh-mldsa87-p384" once GitHub accepts ML-DSA commit signatures.
  gitSshSigningKey = pkgs.writeShellApplication {
    name = "git-ssh-signing-key";
    runtimeInputs = [
      sshPackage
      pkgs.gawk
    ];
    text = ''
      keys="$(ssh-add -L 2>/dev/null || true)"
      key="$(printf '%s\n' "$keys" | awk '$1 == "ecdsa-sha2-nistp384" { print $1 " " $2; exit }')"
      if [ -z "$key" ]; then
        printf 'git-ssh-signing-key: no ecdsa-sha2-nistp384 key found in SSH agent (connect a hardware token or load a signing key)\n' >&2
        exit 1
      fi
      printf 'key::%s\n' "$key"
    '';
  };

  # Embed only the files needed to evaluate packages.<system>.* without pulling
  # built outputs or flake input sources into the Home Manager closure.
  pRepoSrc =
    with lib.fileset;
    toSource {
      root = ../.;
      fileset = unions [
        ../flake.nix
        ../flake.lock
        ../packages.nix
        ../overlays
        ../pkgs/by-name
        ../go.mod
        ../internal
      ];
    };
in
{
  imports = [ ./dev.nix ];

  home.username = lib.mkDefault "owner";

  programs.git = {
    settings = {
      user = {
        inherit email;
        name = "Kenichi Kamiya";
      };

      gpg.ssh.defaultKeyCommand = lib.getExe gitSshSigningKey;

      git-x.user = "kachick";
    };
  };

  xdg.configFile."git/allowed_signers".text = lib.concatMapStrings (
    key: "${email} namespaces=\"git\" ${key}\n"
  ) signingKeys;

  xdg.configFile."p/sources.json".text = builtins.toJSON {
    sources = [
      {
        name = "local";
        flake = "path:${pRepoSrc}";
        overrideNixpkgs = true;
        packages = builtins.attrNames pkgs.local;
      }
      {
        name = "pinned";
        flake = "path:${pRepoSrc}";
        overrideNixpkgs = true;
        packages = builtins.attrNames pkgs.pinned;
      }
    ];
  };

  # - stack manager can not found in https://github.com/nix-community/home-manager/tree/8d243f7da13d6ee32f722a3f1afeced150b6d4da/modules/programs
  xdg.configFile."stack" = {
    source = ../config/stack;
    recursive = true;
  };
}

{ config, lib, ... }:

let
  email = "kachick1@gmail.com";
  signingKeys = import ../config/ssh/signing-keys.nix;
in
{
  imports = [ ./dev.nix ];

  home.username = lib.mkDefault "owner";

  programs.git = {
    settings = {
      user = {
        inherit email;
        name = "Kenichi Kamiya";

        # Separate per-host P-384 signing key until GitHub accepts ssh-mldsa44-ed25519 commit signatures.
        signingkey = "${config.home.homeDirectory}/.ssh/id_ecdsa_p384_signing.pub";
      };

      git-x.user = "kachick";
    };
  };

  xdg.configFile."git/allowed_signers".text = lib.concatMapStrings (
    key: "${email} namespaces=\"git\" ${key}\n"
  ) signingKeys;

  # - stack manager can not found in https://github.com/nix-community/home-manager/tree/8d243f7da13d6ee32f722a3f1afeced150b6d4da/modules/programs
  xdg.configFile."stack" = {
    source = ../config/stack;
    recursive = true;
  };
}

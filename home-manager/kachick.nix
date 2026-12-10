{ lib, ... }:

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

        # Use a key literal so `ssh-keygen -Y sign` works with ssh-agent even without a local .pub file.
        signingkey = lib.mkDefault "key::${signingKeys.nfc}";
      };

      git-x.user = "kachick";
    };
  };

  xdg.configFile."git/allowed_signers".text =
    lib.concatMapStrings (key: "${email} namespaces=\"git\" ${key}\n")
      [
        signingKeys.nfc
        signingKeys.nano
      ];

  # - stack manager can not found in https://github.com/nix-community/home-manager/tree/8d243f7da13d6ee32f722a3f1afeced150b6d4da/modules/programs
  xdg.configFile."stack" = {
    source = ../config/stack;
    recursive = true;
  };
}

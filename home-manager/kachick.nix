{ lib, ... }:

let
  email = "kachick1@gmail.com";
  sshSigningPublicKey = "ecdsa-sha2-nistp384 AAAAE2VjZHNhLXNoYTItbmlzdHAzODQAAAAIbmlzdHAzODQAAABhBL8IMw5O7YQWpdR/h9DSRieBMZHp9cjwXLd9XCqWnLLMi6Hb+pMim50auA5FYwVFeqvKgu4CJDONaHfXX/iQjSCfAO0bSwE4JdTO92Nxu1gSDZtJ7EuhFyM5cdagWfKYGQ==";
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
        signingkey = "key::${sshSigningPublicKey}";
      };

      git-x.user = "kachick";
    };
  };

  xdg.configFile."git/allowed_signers".text = "${email} namespaces=\"git\" ${sshSigningPublicKey}\n";

  # - stack manager can not found in https://github.com/nix-community/home-manager/tree/8d243f7da13d6ee32f722a3f1afeced150b6d4da/modules/programs
  xdg.configFile."stack" = {
    source = ../config/stack;
    recursive = true;
  };
}

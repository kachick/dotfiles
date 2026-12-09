{ lib, ... }:

{
  imports = [ ./dev.nix ];

  home.username = lib.mkDefault "visitor";

  programs.git = {
    settings = {
      commit.gpgsign = lib.mkForce false;

      user = {
        # https://datatracker.ietf.org/doc/html/rfc6761
        email = "foobar@example.com";
        name = "Foo Bar";
      };

      git-x.user = "github";
    };
  };
}

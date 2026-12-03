# Configure SSH_ASKPASS with gopass for environments with encryption tools.
{
  config,
  pkgs,
  lib,
  ...
}:

let
  keyPath = "${config.home.homeDirectory}/.ssh/id_mldsa44_ed25519";
in
{
  home.sessionVariables = {
    # 'force' ignores $DISPLAY. 'prefer' is not enough
    SSH_ASKPASS_REQUIRE = "force";
    # Match only the local SSH key passphrase prompt so SSH_ASKPASS_REQUIRE=force
    # never sends the local key passphrase to remote password or host-key prompts.
    SSH_ASKPASS = pkgs.lib.getExe (
      pkgs.writeShellApplication {
        name = "ssh-ask-pass";
        text = ''
          case "''${1:-}" in
            "Enter passphrase for key '${keyPath}':" | "Enter passphrase for key '${keyPath}': ")
              exec gopass show -o ssh-pass
              ;;
            *)
              exit 1
              ;;
          esac
        '';
        meta.description = "GH-714. Required to be wrapped with one command because of SSH_ASKPASS does not accept arguments.";
        runtimeInputs = with pkgs; [
          gopass
          sequoia-chameleon-gnupg
        ];
        runtimeEnv = {
          GOPASS_GPG_BINARY = lib.getExe pkgs.sequoia-chameleon-gnupg;
        };
      }
    );
  };
}

{ lib, ... }:

{
  imports = [
    ./systemd.nix
  ];

  programs = {
    bash.initExtra = ''
      source "${./wsl_functions.bash}"
    '';

    zsh.initContent = lib.mkOrder 1001 ''
      source_sh "${./wsl_functions.bash}"
    '';
  };
}

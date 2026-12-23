{ ... }:

{
  imports = [
    ./systemd.nix
  ];

  programs = {
    bash.initExtra = ''
      source "${./wsl_functions.bash}"
    '';
  };
}

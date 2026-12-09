{
  pkgs,
  lib,
  ...
}:

{
  home = {
    sessionVariables = {
      # ref: https://github.com/boxdot/gurk-rs/pull/421
      GURK_PASSPHRASE_COMMAND = "${lib.getExe pkgs.passage} show gurk-rs/passphrase";
    };

    packages = with pkgs; [
      gurk-rs
    ];
  };
}

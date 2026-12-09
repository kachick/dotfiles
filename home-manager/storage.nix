{
  pkgs,
  lib,
  ...
}:

{
  home = {
    sessionVariables = {
      # Avoid quotes around arguments because rclone splits RCLONE_PASSWORD_COMMAND without a shell.
      RCLONE_PASSWORD_COMMAND = "${lib.getExe pkgs.passage} show rclone/password";
    };

    packages =
      (with pkgs; [
        rclone
      ])
      ++ (with pkgs.local; [
        rclone-fzf
        filen-cli-rs
      ]);
  };
}

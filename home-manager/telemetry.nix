{
  lib,
  config,
  pkgs,
  ...
}:

{
  home = {
    sessionVariables = {
      # https://github.com/NixOS/nixpkgs/commit/a881767c939773a5f98eef7347d7ba9ba84eb531
      DO_NOT_TRACK = "1";
    };

    activation = {
      # go generally put on .config/go/telemetry, however using the cmd is the recommended way
      # ref: https://go.dev/doc/telemetry
      disableGoTelemetry = config.lib.dag.entryAfter [ "writeBoundary" ] ''
        run ${lib.getExe pkgs.pinned.go_1_27} telemetry off
      '';
    };
  };
}

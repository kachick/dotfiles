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

      # GH-1228: Disable podman-desktop Telemetry.
      # podman-desktop does not provide CLI configurable features likely ENV
      # ref: https://github.com/podman-desktop/podman-desktop/blob/db85f0197406b42dc8a0bd8ef5661e8c19c30e80/.devcontainer/.parent/Containerfile#L36-L38
      disablePodmanDesktopTelemetry =
        let
          configPath = "${config.xdg.dataHome}/containers/podman-desktop/configuration/settings.json";
        in
        config.lib.dag.entryAfter [ "writeBoundary" ] ''
          if [[ -z "''${DRY_RUN:-}" ]]; then
            if [[ -s '${configPath}' ]]; then
              tmpFile="$(mktemp '${configPath}.XXXXXX')"
              if ${lib.getExe pkgs.jq} '. "telemetry.check" = true | . "telemetry.enabled" = false' '${configPath}' > "$tmpFile"; then
                mv "$tmpFile" '${configPath}'
              else
                rm --force "$tmpFile"
                exit 1
              fi
            else
              printf '%s\n' '{"telemetry.enabled": false, "telemetry.check": true}' > '${configPath}'
            fi
          fi
        '';
    };
  };

  # Preparation for home.activation
  xdg.dataFile."containers/podman-desktop/configuration/.keep".text = "";
}

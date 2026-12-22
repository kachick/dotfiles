{
  lib,
  stdenvNoCC,
  fetchurl,
  antigravity-hub,
  buildGo127Module,
  iets,
}:

let
  version = "2.42.0";
  buildId = "6194469217894400";
  wholeVersion = "${version}-${buildId}";

  throwSystem = throw "Unsupported system: ${stdenvNoCC.hostPlatform.system}";

  sourceData = {
    x86_64-linux = fetchurl {
      url = "https://storage.googleapis.com/antigravity-public/antigravity-hub/${wholeVersion}/linux-x64/Antigravity.tar.gz";
      hash = "sha256-PWdjZbr1YgWE3dgeFPJbYtaIb43XUwXsBtKCfL+Jh7I=";
    };
    aarch64-linux = fetchurl {
      url = "https://storage.googleapis.com/antigravity-public/antigravity-hub/${wholeVersion}/linux-arm/Antigravity.tar.gz";
      hash = "sha256-DBIIu72uxVtd8IDwlk0K2RddE+PXDe+C/khY1UnYkXU=";
    };
    aarch64-darwin = fetchurl {
      url = "https://storage.googleapis.com/antigravity-public/antigravity-hub/${wholeVersion}/darwin-arm/Antigravity.zip";
      hash = "sha256-LDFiwwBnvM9Sr2zPu3FIj63z7bOxGFdhKBVMV7B6Si8=";
    };
  };
in
antigravity-hub.overrideAttrs (old: {
  inherit version;

  src = sourceData.${stdenvNoCC.hostPlatform.system} or throwSystem;

  # Upstream renamed the Linux binary from antigravity to antigravity-app in 2.42.0.
  # Drop this override once nixpkgs updates past that change.
  postFixup =
    lib.replaceStrings
      [ "$out/share/antigravity/antigravity " ]
      [ "$out/share/antigravity/antigravity-app " ]
      old.postFixup;

  passthru = (old.passthru or { }) // {
    inherit buildId wholeVersion;
    updateScript = buildGo127Module {
      pname = "antigravity-hub-updater";
      version = "0.0.1";

      __structuredAttrs = true;

      vendorHash = null;
      src =
        with lib.fileset;
        toSource {
          root = ../../../../.;
          fileset = unions [
            ../../../../go.mod
            ../../../../cmd/pkg-update
          ];
        };

      subPackages = [
        "cmd/pkg-update"
      ];

      env.CGO_ENABLED = 0;

      ldflags = [
        "-s"
        "-w"
        "-X main.defaultTarget=antigravity-hub"
        "-X main.ietsBin=${lib.getExe iets}"
      ];

      meta.mainProgram = "pkg-update";
    };
  };

  meta = (old.meta or { }) // {
    changelog = "https://antigravity.google/docs/changelog?tab=app";
  };
})

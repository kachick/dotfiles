{
  lib,
  stdenvNoCC,
  fetchurl,
  antigravity-hub,
  buildGo127Module,
  pinned,
}:

let
  version = "2.39.0";
  buildId = "6460267027103744";
  wholeVersion = "${version}-${buildId}";

  throwSystem = throw "Unsupported system: ${stdenvNoCC.hostPlatform.system}";

  sourceData = {
    x86_64-linux = fetchurl {
      url = "https://storage.googleapis.com/antigravity-public/antigravity-hub/${wholeVersion}/linux-x64/Antigravity.tar.gz";
      hash = "sha256-DzK2Kp/Gpy9lsz8HluDEqhrhmfemnAWB3sNsXvkphqA=";
    };
    aarch64-linux = fetchurl {
      url = "https://storage.googleapis.com/antigravity-public/antigravity-hub/${wholeVersion}/linux-arm/Antigravity.tar.gz";
      hash = "sha256-6WMWbfBO/MvUUW4I3l+HsM+RfNluwxwGVHBmuGkQ/GI=";
    };
    aarch64-darwin = fetchurl {
      url = "https://storage.googleapis.com/antigravity-public/antigravity-hub/${wholeVersion}/darwin-arm/Antigravity.zip";
      hash = "sha256-g6jLYJtpEH5aOEwauiK0WSsrN4E5GqHj27OZCfs0rSw=";
    };
  };
in
antigravity-hub.overrideAttrs (old: {
  inherit version;

  src = sourceData.${stdenvNoCC.hostPlatform.system} or throwSystem;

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
        "-X main.ietsBin=${lib.getExe pinned.iets}"
      ];

      meta.mainProgram = "pkg-update";
    };
  };

  meta = (old.meta or { }) // {
    changelog = "https://antigravity.google/docs/changelog?tab=app";
  };
})

{
  lib,
  stdenvNoCC,
  fetchurl,
  antigravity-hub,
  buildGo127Module,
  pinned,
}:

let
  version = "2.38.0";
  buildId = "4725664708952064";
  wholeVersion = "${version}-${buildId}";

  throwSystem = throw "Unsupported system: ${stdenvNoCC.hostPlatform.system}";

  sourceData = {
    x86_64-linux = fetchurl {
      url = "https://storage.googleapis.com/antigravity-public/antigravity-hub/${wholeVersion}/linux-x64/Antigravity.tar.gz";
      hash = "sha256-fkq2mx5QdPr0OOxmkWvFoezjQFRH/h04FbIOve5P4Hs=";
    };
    aarch64-linux = fetchurl {
      url = "https://storage.googleapis.com/antigravity-public/antigravity-hub/${wholeVersion}/linux-arm/Antigravity.tar.gz";
      hash = "sha256-1uGUuN0jeQP0T1chIZNZ1ate9VdnecbdkDhpqn2bqfY=";
    };
    aarch64-darwin = fetchurl {
      url = "https://storage.googleapis.com/antigravity-public/antigravity-hub/${wholeVersion}/darwin-arm/Antigravity.zip";
      hash = "sha256-NuLZUsumgMOS9UxpSFIC69JTNsjnqG6eYkZ8xkVhHAc=";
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

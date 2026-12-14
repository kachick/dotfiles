{
  lib,
  buildGo127Module,
}:

buildGo127Module {
  pname = "sync-firefox-langpack";
  version = "0.0.1";

  __structuredAttrs = true;

  vendorHash = null;
  src =
    with lib.fileset;
    toSource {
      root = ../../../../.;
      fileset = unions [
        ../../../../go.mod
        ./.
      ];
    };

  subPackages = [
    "pkgs/by-name/sy/sync-firefox-langpack"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  meta = {
    description = "Sync Firefox Japanese language pack version and hash with nixpkgs";
    mainProgram = "sync-firefox-langpack";
  };
}

{
  lib,
  buildGo127Module,
  ...
}:

buildGo127Module (finalAttrs: {
  pname = "nixos-helper";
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
    "pkgs/by-name/ni/${finalAttrs.pname}"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  meta = {
    description = "Repository-internal NixOS activation and systemd service helper";
    mainProgram = finalAttrs.pname;
    platforms = lib.platforms.linux;
  };
})

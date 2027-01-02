{
  lib,
  buildGo127Module,
}:

buildGo127Module {
  pname = "cosmic-show-desktop";
  version = "0.1.0";

  __structuredAttrs = true;

  src =
    with lib.fileset;
    toSource {
      root = ../../../../.;
      fileset = unions [
        ../../../../go.mod
        ../../../../internal/safeguard
        (difference ./. (maybeMissing ./README.md))
      ];
    };

  vendorHash = null;

  subPackages = [ "pkgs/by-name/co/cosmic-show-desktop" ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  meta = {
    description = "Temporary Show Desktop toggle for COSMIC Wayland (until cosmic-comp#1504)";
    license = lib.licenses.mit;
    mainProgram = "cosmic-show-desktop";
    platforms = lib.platforms.linux;
  };
}

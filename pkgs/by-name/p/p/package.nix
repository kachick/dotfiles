{
  lib,
  buildGo127Module,
  nixpkgs,
  localPackageNames ? [ ],
  pinnedPackageNames ? [ ],
}:
let
  repoSrc =
    with lib.fileset;
    toSource {
      root = ../../../..;
      fileset = unions [
        ../../../../flake.nix
        ../../../../flake.lock
        ../../../../packages.nix
        ../../../../overlays
        ../../../../pkgs/by-name
        ../../../../go.mod
        ../../../../internal
      ];
    };
in
buildGo127Module {
  pname = "p";
  version = "0.0.1";

  __structuredAttrs = true;

  vendorHash = null;
  src =
    with lib.fileset;
    toSource {
      root = ../../../..;
      fileset = unions [
        ../../../../go.mod
        ./.
      ];
    };

  subPackages = [
    "pkgs/by-name/p/p"
  ];

  env.CGO_ENABLED = 0;

  # Use the flake input store path instead of pkgs.path (a path value) to avoid re-copying nixpkgs into the store.
  # repoSrc embeds only the files needed to evaluate packages.<system>.* without pulling built outputs or flake input sources.
  ldflags = [
    "-s"
    "-w"
    "-X main.nixpkgsPath=${nixpkgs}"
    "-X main.repoSrcPath=${repoSrc}"
    "-X main.localPackagesCSV=${lib.concatStringsSep "," localPackageNames}"
    "-X main.pinnedPackagesCSV=${lib.concatStringsSep "," pinnedPackageNames}"
  ];

  meta = {
    description = "Run a shell or command with packages from this dotfiles repository and nixpkgs";
    mainProgram = "p";
  };
}

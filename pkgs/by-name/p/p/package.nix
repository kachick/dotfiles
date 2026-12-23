{
  lib,
  buildGo127Module,
  makeBinaryWrapper,
  nixpkgs,
}:
buildGo127Module {
  pname = "p";
  version = "0.0.1";

  __structuredAttrs = true;

  nativeBuildInputs = [
    makeBinaryWrapper
  ];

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

  ldflags = [
    "-s"
    "-w"
  ];

  # Use the flake input store path instead of pkgs.path (a path value) to avoid re-copying nixpkgs into the store.
  # Inject it via a dedicated env var rather than global NIX_PATH so nix shell child processes do not inherit NIX_PATH.
  postFixup = ''
    wrapProgram "$out/bin/p" \
      --set-default P_NIXPKGS_PATH "${nixpkgs}"
  '';

  meta = {
    description = "Run a shell or command with packages from nixpkgs and optional flake sources";
    mainProgram = "p";
  };
}

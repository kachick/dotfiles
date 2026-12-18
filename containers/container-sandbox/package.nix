{
  pkgs,
}:

let
  buildGo127Module = pkgs.buildGo127Module.override {
    go = pkgs.pinned.go_1_27;
  };
in
buildGo127Module {
  pname = "container-sandbox";
  version = "0.0.1";

  __structuredAttrs = true;

  vendorHash = null;

  src =
    with pkgs.lib.fileset;
    toSource {
      root = ../..;
      fileset = unions [
        ../../go.mod
        ./.
      ];
    };

  subPackages = [
    "containers/container-sandbox"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  meta = {
    description = "Lifecycle CLI for the dotfiles Podman container sandbox";
    license = pkgs.lib.licenses.mit;
    mainProgram = "container-sandbox";
  };
}

{
  pkgs,
  declaredRunner,
}:

let
  buildGo127Module = pkgs.buildGo127Module.override {
    go = pkgs.pinned.go_1_27;
  };
in
buildGo127Module {
  pname = "microvm-sandbox";
  version = "0.0.1";

  __structuredAttrs = true;

  nativeBuildInputs = [
    pkgs.makeWrapper
  ];

  vendorHash = null;

  src =
    with pkgs.lib.fileset;
    toSource {
      root = ../../..;
      fileset = unions [
        ../../../go.mod
        ../../../internal/safeguard
        ./microvm-sandbox
      ];
    };

  subPackages = [
    "nixos/hosts/sandbox/microvm-sandbox"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  postFixup = ''
    wrapProgram $out/bin/microvm-sandbox \
      --prefix PATH : "${
        pkgs.lib.makeBinPath [
          pkgs.fzf
          pkgs.gum
          pkgs.pinned.openssh_10_7
        ]
      }" \
      --set-default MICROVM_RUN "${declaredRunner}/bin/microvm-run"
  '';

  meta = {
    description = "Lifecycle CLI for the NixOS microvm sandbox";
    mainProgram = "microvm-sandbox";
  };
}

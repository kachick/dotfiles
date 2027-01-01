{
  pkgs,
  declaredRunner,
}:

let
  buildGo127Module = pkgs.buildGo127Module.override {
    go = pkgs.pinned.go_1_27;
  };

  # Build the Go binary separately from declaredRunner so guest config edits
  # only re-wrap the binary instead of recompiling and retesting Go code.
  unwrapped = buildGo127Module {
    pname = "microvm-sandbox-unwrapped";
    version = "0.0.1";

    __structuredAttrs = true;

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

    meta = {
      description = "Lifecycle CLI for the NixOS microvm sandbox";
      mainProgram = "microvm-sandbox";
    };
  };
in
pkgs.symlinkJoin {
  name = "microvm-sandbox-${unwrapped.version}";
  paths = [ unwrapped ];
  nativeBuildInputs = [ pkgs.makeWrapper ];
  postBuild = ''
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
  passthru = {
    inherit unwrapped;
  };
  meta = unwrapped.meta;
}

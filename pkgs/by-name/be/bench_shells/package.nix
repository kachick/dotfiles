{
  lib,
  buildGo127Module,
  makeWrapper,
  hyperfine,
  zsh,
  bashInteractive,
  brush,
  nushell,
  ...
}:

buildGo127Module (finalAttrs: {
  pname = "bench_shells";
  version = "0.0.1";

  __structuredAttrs = true;

  nativeBuildInputs = [
    makeWrapper
  ];

  nativeCheckInputs = [
    bashInteractive
  ];

  checkFlags = [ "-tags=integration" ];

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
    "pkgs/by-name/be/${finalAttrs.pname}"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  # Suffix PATH so user-installed shells in PATH stay preferred while missing ones still resolve.
  postFixup = ''
    wrapProgram $out/bin/${finalAttrs.meta.mainProgram} \
      --suffix PATH : "${
        lib.makeBinPath [
          hyperfine
          zsh
          bashInteractive
          brush
          nushell
        ]
      }"
  '';

  meta = {
    description = "Measure interactive shell startup speed to first prompt using PTY";
    mainProgram = finalAttrs.pname;
  };
})

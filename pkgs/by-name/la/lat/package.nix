{
  lib,
  buildGo127Module,
  makeWrapper,
  gitMinimal,
  local,
  ...
}:

buildGo127Module (finalAttrs: {
  pname = "lat";
  version = "0.0.1";

  __structuredAttrs = true;

  nativeBuildInputs = [
    makeWrapper
  ];

  nativeCheckInputs = [
    gitMinimal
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
    "pkgs/by-name/la/${finalAttrs.pname}"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  postFixup = ''
    wrapProgram $out/bin/${finalAttrs.meta.mainProgram} \
      --prefix PATH : "${
        lib.makeBinPath [
          gitMinimal
          local.la
        ]
      }"
  '';

  meta = {
    description = "ls all and tree";
    mainProgram = finalAttrs.pname;
  };
})

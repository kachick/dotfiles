{
  lib,
  buildGo127Module,
  makeWrapper,
  openssh,
  passage,
}:

buildGo127Module {
  pname = "unlock-ssh-keys";
  version = "0.0.1";

  __structuredAttrs = true;

  nativeBuildInputs = [
    makeWrapper
  ];

  nativeCheckInputs = [
    openssh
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
    "pkgs/by-name/un/unlock-ssh-keys"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  # Suffix PATH so user-configured ssh-add, ssh-keygen, and passage stay preferred.
  postFixup = ''
    wrapProgram $out/bin/unlock-ssh-keys \
      --suffix PATH : "${
        lib.makeBinPath [
          openssh
          passage
        ]
      }"
  '';

  meta = {
    description = "Load YubiKey PIV Git signing keys and passage-backed SSH login keys into ssh-agent";
    license = lib.licenses.mit;
    mainProgram = "unlock-ssh-keys";
  };
}

{
  lib,
  buildGo127Module,
  makeWrapper,
  networkmanager,
  systemd,
}:

buildGo127Module {
  pname = "doctor";
  version = "0.0.1";

  __structuredAttrs = true;

  nativeBuildInputs = [
    makeWrapper
  ];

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
    "pkgs/by-name/do/doctor"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  # Suffix PATH so system-configured nmcli and resolvectl stay preferred.
  postFixup = ''
    wrapProgram $out/bin/doctor \
      --suffix PATH : "${
        lib.makeBinPath [
          networkmanager
          systemd
        ]
      }"
  '';

  meta = {
    description = "Personal host diagnostics and quick remediation CLI";
    license = lib.licenses.mit;
    mainProgram = "doctor";
    platforms = lib.platforms.linux;
  };
}

{
  lib,
  buildGo127Module,
  makeWrapper,
  openssh,
}:

buildGo127Module {
  pname = "git-ssh-sign";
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
    "pkgs/by-name/gi/git-ssh-sign"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  # Suffix PATH so user-configured ssh-keygen stays preferred while still
  # working when git runs with a minimal PATH.
  postFixup = ''
    wrapProgram $out/bin/git-ssh-sign \
      --suffix PATH : "${lib.makeBinPath [ openssh ]}"
  '';

  meta = {
    description = "Wrap ssh-keygen for Git SSH signing with YubiKey touch prompts and timeout retries";
    license = lib.licenses.mit;
    mainProgram = "git-ssh-sign";
  };
}

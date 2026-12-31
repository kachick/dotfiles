{
  lib,
  buildGo127Module,
  fetchFromGitHub,
  nix-update-script,
  versionCheckHook,
}:

# This package is a personal fork of https://github.com/NixOS/nixpkgs/pull/603118 because it is unmerged

buildGo127Module (finalAttrs: {
  pname = "betterleaks";
  version = "2.0.3";
  __structuredAttrs = true;

  src = fetchFromGitHub {
    owner = "betterleaks";
    repo = "betterleaks";
    tag = "v${finalAttrs.version}";
    hash = "sha256-1Y9xWnatnJkayvBwbI9VZcqu8JSJ7GUFty5rz314jYo=";
  };

  vendorHash = "sha256-lpno7O9u27gSlCNjkEmPTXsqDKI8Q0/XdFmI0JAk/Ss=";

  ldflags = [
    "-s"
    "-X=github.com/betterleaks/betterleaks/v2/version.Version=${finalAttrs.version}"
  ];

  subPackages = [
    "."
  ];

  env.CGO_ENABLED = 0;

  nativeInstallCheckInputs = [
    versionCheckHook
  ];
  doInstallCheck = true;
  versionCheckProgram = "${placeholder "out"}/bin/betterleaks";
  versionCheckProgramArg = "version";

  passthru.updateScript = nix-update-script {
    extraArgs = [
      # nix-update does not pass --flake to child scripts: https://github.com/Mic92/nix-update/pull/330
      "--flake"
      "--use-github-releases"
    ];
  };

  meta = {
    description = "Scan code for secrets";
    homepage = "https://github.com/betterleaks/betterleaks";
    changelog = "https://github.com/betterleaks/betterleaks/releases/tag/v${finalAttrs.version}";
    license = lib.licenses.mit;
    maintainers = with lib.maintainers; [
      kachick
    ];
    mainProgram = "betterleaks";
  };
})

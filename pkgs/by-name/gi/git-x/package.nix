{
  bashInteractive,
  bat,
  betterleaks,
  buildGo127Module,
  coreutils,
  direnv,
  eza,
  fzf,
  gh,
  gitMinimal,
  gum,
  installShellFiles,
  lib,
  makeWrapper,
  riffdiff,
  ripgrep,
  runCommand,
  stdenv,
  typos,
  ...
}:

buildGo127Module (finalAttrs: {
  pname = "git-x";
  version = "0.0.1";

  __structuredAttrs = true;

  nativeBuildInputs = [
    installShellFiles
    makeWrapper
  ];

  wrapperPath = lib.makeBinPath [
    bat
    betterleaks
    coreutils
    direnv
    eza
    fzf
    gh
    gitMinimal
    gum
    riffdiff
    ripgrep
    typos
  ];

  postInstall = lib.optionalString (stdenv.buildPlatform.canExecute stdenv.hostPlatform) ''
    installShellCompletion --cmd ${finalAttrs.meta.mainProgram} \
      --bash <("$out/bin/${finalAttrs.meta.mainProgram}" completion bash) \
      --zsh <("$out/bin/${finalAttrs.meta.mainProgram}" completion zsh)
  '';

  postFixup = ''
    wrapProgram $out/bin/${finalAttrs.meta.mainProgram} \
      --prefix PATH : "${finalAttrs.wrapperPath}"
  '';

  # Run fast pure Go unit tests in checkPhase and move slow fork-heavy
  # external-binary tests (git, fzf, direnv, bash, riff, bat) to passthru.tests
  # so the main package stays fast to build and cache.
  doCheck = true;

  doInstallCheck = true;
  installCheckPhase = ''
    runHook preInstallCheck
    "$out/bin/git-x" help >/dev/null
    tmp="$(mktemp -d)"
    ${gitMinimal}/bin/git init --bare --initial-branch=main "$tmp/repo/.git" >/dev/null
    worktree="$(env -i HOME="$tmp" "$out/bin/git-x" init-clean-bare "$tmp/repo")"
    test "$worktree" = "$tmp/repo/main"
    test -d "$worktree"
    runHook postInstallCheck
  '';

  passthru.tests.integration =
    runCommand "git-x-integration-tests"
      {
        nativeBuildInputs = [
          finalAttrs.finalPackage.go
          bashInteractive
          bat
          direnv
          fzf
          gitMinimal
          riffdiff
        ];
      }
      ''
        export CGO_ENABLED=0
        export HOME="$TMPDIR/home"
        export GOCACHE="$TMPDIR/go-cache"
        export GOPATH="$TMPDIR/gopath"
        mkdir -p "$HOME" "$GOCACHE" "$GOPATH"
        cd ${finalAttrs.src}
        go test -tags=integration ./pkgs/by-name/gi/git-x/...
        touch "$out"
      '';

  vendorHash = null;
  src =
    with lib.fileset;
    toSource {
      root = ../../../../.;
      fileset = unions [
        ../../../../go.mod
        ../../../../internal/plamocache
        ../../../../internal/safeguard
        (difference ./. (maybeMissing ./README.md))
      ];
    };

  subPackages = [
    "pkgs/by-name/gi/${finalAttrs.pname}"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
    "-X main.TyposConfigPath=${../../../../typos.toml}"
  ];

  meta = {
    description = "Unified Git and GitHub workflow helper CLI";
    mainProgram = finalAttrs.pname;
  };
})

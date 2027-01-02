{
  lib,
  buildGo127Module,
  makeWrapper,
  fzf,
  wtype,
}:

buildGo127Module {
  pname = "clipring";
  version = "0.1.0";

  __structuredAttrs = true;

  src =
    with lib.fileset;
    toSource {
      root = ../../../../.;
      fileset = unions [
        ../../../../go.mod
        ../../../../internal/safeguard
        (difference ./. (maybeMissing ./README.md))
      ];
    };

  vendorHash = null;

  subPackages = [ "pkgs/by-name/cl/clipring" ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  nativeBuildInputs = [ makeWrapper ];

  postInstall = ''
    install -Dm644 pkgs/by-name/cl/clipring/gnome-extension/metadata.json \
      "$out/share/gnome-shell/extensions/clipring@kachick.dev/metadata.json"
    install -Dm644 pkgs/by-name/cl/clipring/gnome-extension/extension.js \
      "$out/share/gnome-shell/extensions/clipring@kachick.dev/extension.js"
  '';

  postFixup = ''
    wrapProgram "$out/bin/clipring" \
      --prefix PATH : "${
        lib.makeBinPath [
          fzf
          wtype
        ]
      }"
  '';

  passthru = {
    extensionUuid = "clipring@kachick.dev";
  };

  meta = {
    description = "Zero-dependency Go clipboard manager for GNOME and COSMIC Wayland";
    license = lib.licenses.mit;
    mainProgram = "clipring";
    platforms = lib.platforms.linux;
  };
}

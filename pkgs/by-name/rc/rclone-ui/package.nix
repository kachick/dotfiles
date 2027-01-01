{
  lib,
  buildGo127Module,
  buildNpmPackage,
  fetchFromGitHub,
  fetchpatch,
  nodejs_24,
  pkg-config,
  wrapGAppsHook4,
  gtk4,
  webkitgtk_6_0,
  gtk4-layer-shell,
  glib-networking,
  gst_all_1,
  binutils,
  nix-update-script,
}:

buildGo127Module (finalAttrs: {
  pname = "rclone-ui";
  version = "4.0.0";

  __structuredAttrs = true;

  src = fetchFromGitHub {
    owner = "rclone";
    repo = "rclone-ui";
    tag = "v${finalAttrs.version}";
    hash = "sha256-ljsr98e5b6FfSJMDpPEtjstf88JhNwEpZ18tf+PopqM=";
  };

  # Backport upstream fix for GNOME Shell SIGABRT (mutter !priv->frame_in_progress)
  # when opening the launcher. Drop when updating to v4.0.1+.
  # https://github.com/rclone/rclone-ui/issues/290
  patches = [
    (fetchpatch {
      name = "rclone-ui-gnome-launcher-after-first-frame.patch";
      url = "https://github.com/rclone/rclone-ui/commit/dba3bb2792d386571286feae7431820156fd7121.patch";
      hash = "sha256-28ve1o4FvnYKpWs4xZODT51SAz06JUkivoNCADBEO6I=";
    })
  ];

  vendorHash = "sha256-iAPdftn32i+o9wdoIViFZboaRt130VwqRhZvsZeArDM=";

  # Block telemetry and GNOME extension edits at build time so future updates
  # fail the build if upstream changes these paths. Also add gtk4 to link_linux.go
  # because gtk4-layer-shell-0.pc lists gtk4 under Requires.private.
  postPatch = ''
    substituteInPlace core/telemetry/key_production.go \
      --replace-fail 'var Key = ""' 'var Key = ""' \
      --replace-fail 'func buildKey() string  { return Key }' 'func buildKey() string  { return "" }'

    substituteInPlace core/telemetry/telemetry.go \
      --replace-fail 'const Host = "https://us.i.posthog.com"' 'const Host = ""' \
      --replace-fail 'return s.o.Key != "" && !s.o.DoNotTrack && st.Enabled && st.ID != ""' 'return false'

    substituteInPlace app/launcher/view/linux/gnome/ensure_linux.go \
      --replace-fail 'func Ensure(ctx context.Context, log *slog.Logger, acks Acks) {' 'func Ensure(ctx context.Context, log *slog.Logger, acks Acks) {'

    cat <<'EOF' > app/launcher/view/linux/gnome/ensure_linux.go
    //go:build linux

    package gnome

    import (
    	"context"
    	"log/slog"
    )

    func Ensure(context.Context, *slog.Logger, Acks) {}
    EOF

    substituteInPlace app/launcher/view/linux/link_linux.go \
      --replace-fail '#cgo pkg-config: gtk4-layer-shell-0' '#cgo pkg-config: gtk4-layer-shell-0 gtk4'
  '';

  nativeBuildInputs = [
    pkg-config
    wrapGAppsHook4
  ];

  buildInputs = [
    gtk4
    webkitgtk_6_0
    gtk4-layer-shell
    glib-networking
    gst_all_1.gstreamer
    gst_all_1.gst-plugins-base
    gst_all_1.gst-plugins-good
    gst_all_1.gst-plugins-bad
    gst_all_1.gst-plugins-ugly
    gst_all_1.gst-libav
  ];

  subPackages = [ "." ];

  tags = [
    "production"
    "noselfupdate"
  ];

  ldflags = [
    "-s"
    "-w"
    "-X"
    "github.com/rclone/rclone-ui/core/version.App=${finalAttrs.version}"
  ];

  # Linux requires CGO for Wails v3 (GTK 4 + WebKitGTK 6.0) and gtk4-layer-shell.
  env.CGO_ENABLED = "1";

  # Run in postConfigure (not inherited by goModules) so vendor/ is ready without overrideModAttrs.
  postConfigure = ''
    go run -mod=vendor tools/zstdassets/main.go -src "${finalAttrs.passthru.frontend}" -dst app/assets/dist
    rclone_version="$(go list -m -f '{{.Version}}' github.com/rclone/rclone)"
    ldflags+=("-X" "github.com/rclone/rclone/fs.Version=''${rclone_version}")
  '';

  # Upstream Go tests need FUSE, D-Bus, or network access not available in the Nix sandbox.
  doCheck = false;

  # Set DO_NOT_TRACK at runtime as an extra guard on top of the build-time patch.
  preFixup = ''
    gappsWrapperArgs+=(--set DO_NOT_TRACK 1)
  '';

  postInstall = ''
    mv "$out/bin/rclone-ui" "$out/bin/rcui"

    substitute build/linux/org.rclone.ui.desktop org.rclone.ui.desktop \
      --replace-fail 'Exec=/usr/bin/rcui' 'Exec=rcui'
    install -Dm644 org.rclone.ui.desktop "$out/share/applications/org.rclone.ui.desktop"
    install -Dm644 build/linux/org.rclone.ui.metainfo.xml "$out/share/metainfo/org.rclone.ui.metainfo.xml"

    for size in 32 128 256 512; do
      install -Dm644 "build/linux/icons/''${size}x''${size}.png" \
        "$out/share/icons/hicolor/''${size}x''${size}/apps/org.rclone.ui.png"
    done

    install -Dm644 app/launcher/view/linux/gnome/metadata.json \
      "$out/share/gnome-shell/extensions/launcher@rclone.org/metadata.json"
    install -Dm644 app/launcher/view/linux/gnome/extension.js \
      "$out/share/gnome-shell/extensions/launcher@rclone.org/extension.js"
  '';

  nativeInstallCheckInputs = [
    binutils
  ];
  doInstallCheck = true;

  # versionCheckHook only accepts single-token args, whereas rcui prints the app
  # version via `rcui update --check` and the bundled rclone build tags via `rcui version`.
  # Also verify telemetry/gsettings removal and gtk4-layer-shell link order.
  installCheckPhase = ''
    runHook preInstallCheck

    HOME="$TMPDIR" "$out/bin/rcui" update --check | grep -Fq "Rclone UI ${finalAttrs.version}"
    HOME="$TMPDIR" "$out/bin/rcui" version | grep -Fq 'noselfupdate'

    ! grep -Fqa 'us.i.posthog.com' "$out/bin/.rcui-wrapped"
    ! grep -Fqa 'org.gnome.Shell.Extensions' "$out/bin/.rcui-wrapped"
    ! grep -Fqa 'enabled-extensions' "$out/bin/.rcui-wrapped"

    layer=0
    wayland=0
    i=0
    while IFS= read -r lib; do
      i=$((i + 1))
      case "$lib" in
        libgtk4-layer-shell.so.0) layer=$i ;;
        libwayland-client.so.0) wayland=$i ;;
      esac
    done < <(readelf -d "$out/bin/.rcui-wrapped" | sed -n 's/.*(NEEDED).*\[\(.*\)\]$/\1/p')
    test "$layer" -ne 0
    if [ "$wayland" -ne 0 ]; then
      test "$layer" -lt "$wayland"
    fi

    runHook postInstallCheck
  '';

  passthru = {
    extensionUuid = "launcher@rclone.org";

    # Separate buildNpmPackage derivation keeps both goModules and npmDeps free of
    # user-repo FOD overrides (which trip iets [fod] lint).
    frontend = buildNpmPackage {
      pname = "rclone-ui-frontend";
      inherit (finalAttrs) version src;

      __structuredAttrs = true;

      nodejs = nodejs_24;
      npmDepsHash = "sha256-nuKTdaXRkBsTkLSDZ6UGjxOqCo7NbSioENlmSZevAX0=";

      # @zappicon/react ships a lifecycle script calling `npx only-allow pnpm`, which fails offline.
      npmFlags = [ "--ignore-scripts" ];

      installPhase = ''
        runHook preInstall
        cp -r dist "$out"
        runHook postInstall
      '';
    };

    updateScript = nix-update-script {
      extraArgs = [
        # nix-update does not pass --flake to child scripts: https://github.com/Mic92/nix-update/pull/330
        "--flake"
        "--use-github-releases"
        "--version-regex=^v([0-9.]+)$"
        "--subpackage"
        "frontend"
      ];
    };
  };

  meta = {
    description = "Cross-platform desktop GUI for rclone & S3";
    homepage = "https://github.com/rclone/rclone-ui";
    downloadPage = "https://github.com/rclone/rclone-ui";
    changelog = "https://github.com/rclone/rclone-ui/releases/tag/v${finalAttrs.version}";
    license = lib.licenses.asl20;
    maintainers = with lib.maintainers; [
      kachick
    ];
    mainProgram = "rcui";
    platforms = lib.platforms.linux;
  };
})

{
  lib,
  buildGo127Module,
}:

buildGo127Module {
  pname = "cosmic-panel-spacer";
  version = "0.1.0";

  __structuredAttrs = true;

  src =
    with lib.fileset;
    toSource {
      root = ../../../../.;
      fileset = unions [
        ../../../../go.mod
        (difference ./. (maybeMissing ./README.md))
      ];
    };

  vendorHash = null;

  subPackages = [ "pkgs/by-name/co/cosmic-panel-spacer" ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
  ];

  # cosmic-panel tracks applets by desktop ID, so install distinct numbered
  # slots to allow placing more than one separator on the same panel.
  postInstall = ''
    mkdir --parents "$out/share/applications"
    for slot in 1 2 3; do
      cat > "$out/share/applications/dev.kachick.CosmicPanelSpacer''${slot}.desktop" <<EOF
    [Desktop Entry]
    Name=Panel Spacer ''${slot}
    Comment=Minimal separator applet for COSMIC Panel
    Type=Application
    Exec=$out/bin/cosmic-panel-spacer --app-id dev.kachick.CosmicPanelSpacer''${slot}
    Terminal=false
    Categories=COSMIC;
    NoDisplay=true
    X-CosmicApplet=true
    EOF
      sed --in-place 's/^    //' "$out/share/applications/dev.kachick.CosmicPanelSpacer''${slot}.desktop"
    done
  '';

  meta = {
    description = "Minimal Go Wayland separator applet for COSMIC Panel";
    license = lib.licenses.mit;
    mainProgram = "cosmic-panel-spacer";
    platforms = lib.platforms.linux;
  };
}

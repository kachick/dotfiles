# cosmic-panel-spacer

Minimal Go Wayland applet that draws a thin vertical separator (or blank spacer) on COSMIC Panel.

## Motivation

COSMIC Panel does not ship a built-in separator or spacer applet to group icon clusters on the top bar.
Writing a small standard-library Go Wayland client avoids maintaining an external Rust applet package and keeps builds fast with `vendorHash = null`.

## Sunset criteria

Remove this package and switch `plugins_wings` in `home-manager/cosmic.nix` once upstream `cosmic-applets` ships a built-in separator or spacer applet.

## Usage

```bash
cosmic-panel-spacer --app-id dev.kachick.CosmicPanelSpacer1 --width 9 --height 24 --style line
```

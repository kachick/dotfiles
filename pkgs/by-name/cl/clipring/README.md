# clipring

Personal clipboard history daemon and `fzf` picker written in standard-library Go for GNOME Wayland and COSMIC Wayland.

## Motivation

Most Wayland clipboard managers depend on `ext-data-control-v1` or `zwlr-data-control-manager-v1`, which GNOME Mutter does not expose, while GNOME-only extensions do not carry over to COSMIC.

`clipring` keeps one history store, IPC socket, and Ghostty + `fzf` picker across both desktops:

- **COSMIC / wlroots**: connects directly to the Wayland socket using `ext_data_control_manager_v1` (preferred) or `zwlr_data_control_manager_v1`. Set `COSMIC_DATA_CONTROL_ENABLED=1` in the COSMIC session environment.
- **GNOME Wayland**: pairs with the bundled headless GNOME Shell extension (`clipring@kachick.dev`) that bridges `Meta.Selection` and `St.Clipboard` over `$XDG_RUNTIME_DIR/clipring/daemon.sock` without UI widgets or focus-stealing popups.

## Behavior

- Tracks plain text (up to 1 MiB) and PNG images (up to 16 MiB).
- Skips entries carrying password manager hints (`x-kde-passwordManagerHint` and concealed pasteboard types).
- Keeps unpinned history in memory only; saves pinned entries atomically (`0600`) to `$XDG_DATA_HOME/clipring/pinned.json`.

## Usage

```bash
# Check active backend and entry counts
clipring status

# Open interactive picker in the current terminal or in a Ghostty popup
clipring pick
clipring popup
```

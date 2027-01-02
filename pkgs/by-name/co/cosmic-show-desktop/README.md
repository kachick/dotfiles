# cosmic-show-desktop

Zero-dependency Go helper that toggles "Show Desktop" (`Super+d`) on the active COSMIC Wayland workspace.

## Motivation & Sunset Criteria

COSMIC does not yet implement a native `ShowDesktop` shortcut action (`pop-os/cosmic-comp#1504`).
Instead of patching `cosmic-comp` and triggering Rust rebuilds, this helper talks directly to the COSMIC Wayland protocols (`ext_foreign_toplevel_list_v1`, `zcosmic_toplevel_info_v1`, `zcosmic_toplevel_management_v1`, and `ext_workspace_manager_v1` / `zcosmic_workspace_manager_v1`) to minimize visible windows on the active workspace and restore only those windows on the next press.

- **Upstream tracking**: <https://github.com/pop-os/cosmic-comp/issues/1504>
- **Sunset**: Once upstream ships native `ShowDesktop`, remove this package and switch the `Super+d` binding in `home-manager/cosmic.nix` to the built-in action. Auto-detecting upstream arrival from Wayland protocols is not practical because shortcut actions live in `cosmic-settings-daemon`'s compiled enum.

## Behavior

- Minimizes all visible windows on the active workspace (including sticky windows) and saves their `ext_foreign_toplevel_handle_v1` identifiers to `$XDG_RUNTIME_DIR/cosmic-show-desktop/state.json` (`0600`, atomic write).
- When no visible windows remain on the active workspace, restores only the saved identifiers that are still minimized on that workspace, keeping previously minimized windows untouched.
- Leaves windows on inactive workspaces untouched.

## Usage

```bash
# Toggle showing the desktop on the active COSMIC workspace
cosmic-show-desktop
```

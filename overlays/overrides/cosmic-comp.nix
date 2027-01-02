{ prev }:

# Preserve physically held modifiers when virtual keyboard clients (such as fcitx5)
# send absolute modifier masks or trigger keymap swaps on focus change.
# Without this, holding Super while moving focus into a text-input-v3 window (like Chrome)
# clears Super inside cosmic-comp so the next Super+Arrow leaks to the app.
# Drop once upstream virtual keyboard rework lands (https://github.com/pop-os/cosmic-comp/issues/2959).
#
# Also stop directional Focus and Move actions from switching workspaces at layout edges
# in any workspace layout direction (vertical or horizontal), falling back directly to
# output switching instead. Drop once upstream adds a setting for this
# (https://github.com/pop-os/cosmic-comp/issues/2525).
#
# Also hide the active window hint when tiling is off on the workspace or when
# at most one visible window is open across all outputs. Drop once upstream
# adds an option for this (https://github.com/pop-os/cosmic-comp/issues/791).
prev.cosmic-comp.overrideAttrs (old: {
  patches = (old.patches or [ ]) ++ [
    ../patches/cosmic-comp-preserve-physical-modifiers-on-virtual-keyboard.patch
    ../patches/cosmic-comp-disable-focus-move-workspace-switch.patch
    ../patches/cosmic-comp-active-hint-tiling-multi-window.patch
  ];
  # Upstream sets `lto = "fat"` and nixpkgs sets `separateDebugInfo = true`
  # (which adds `-g -C strip=none`), running out of memory on ~16 GB runners.
  # Use thin LTO and drop unused debug info so CI builds fit in memory.
  separateDebugInfo = false;
  env = (old.env or { }) // {
    CARGO_PROFILE_RELEASE_LTO = "thin";
  };
})

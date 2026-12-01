{ lib, ... }:

attrs:

# Fail-closed guard against the removed custom wrapper key.
assert lib.assertMsg (
  !(attrs ? additionalGroups)
) "mkUser: use standard extraGroups instead of additionalGroups";

let
  # Keep privileged groups (wheel, libvirtd, input, uinput) out of defaults so
  # normal and ephemeral accounts cannot escalate via sudo, libvirt, or raw input devices.
  # Keyboard remapping runs via the isolated services.kanata systemd unit instead.
  defaultGroups = [
    "networkmanager"
    "scanner"
    "lp" # Scanner
  ];
in
# Use lib.mkMerge instead of `//` so list options like extraGroups and packages
# combine naturally while conflicting scalar options fail evaluation instead of
# silently overriding defaults.
lib.mkMerge [
  {
    isNormalUser = true;
    extraGroups = defaultGroups;
    packages = [
      # Don't install unfree packages such as spotify.
      # Use Web Player or PWA
    ];
  }
  attrs
]

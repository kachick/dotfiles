# GUI

## GNOME

Q: How to reload GNOME on wayland settings without reboot?\
A: [`SUPER+L`](https://superuser.com/a/1740160)

Q: How to check current settings?\
A: Use `gsettings` or [`dconf-editor`](https://wiki.nixos.org/wiki/GNOME)

```bash
gsettings get org.gnome.desktop.lockdown disable-lock-screen
gsettings list-recursively org.gnome.shell.keybindings | fzf
```

Q: How to persist this config from settings menu?\
A: `dconf watch /`

Q: Why default-apps changes will not be appeared in dconf watch?\
A: Use `xdg.mimeApps` module in home-manager

Q: [Broken cursor as white square](https://github.com/NixOS/nixpkgs/issues/140505#issuecomment-1637341617)\
A: `dconf reset /org/gnome/desktop/interface/cursor-theme`

## COSMIC

Desktop hosts enable both COSMIC and GNOME with GDM defaulting to `cosmic`.
To switch between COSMIC and GNOME, select the user on the GDM login screen and pick the session from the bottom-right gear menu.
Hosts that should default to GNOME (such as tablets) can set `services.displayManager.defaultSession = "gnome";`.

COSMIC settings live as RON files under `~/.config/cosmic/` and are synced as writable files via Home Manager so COSMIC Settings UI edits keep working.
COSMIC-specific default apps are overridden in `~/.config/cosmic-mimeapps.list` so COSMIC apps open by default while GNOME apps (such as Nautilus and GNOME Text Editor) stay launchable from COSMIC Launcher.

### Known Issues

- Wi-Fi visible network list starts empty (showing only the connected network): COSMIC 1.12 (`cosmic-applet-network` and `cosmic-settings`) reads cached access points from NetworkManager without triggering an active scan ([cosmic-applets#1549](https://github.com/pop-os/cosmic-applets/issues/1549), [cosmic-epoch#3863](https://github.com/pop-os/cosmic-epoch/issues/3863)). Opening and closing connection settings (`nm-connection-editor`) or running `nmcli device wifi rescan` populates the list.
- Connection editor (`nm-connection-editor`) loses its top-right close button when tiled: `cosmic-settings` spawns `nm-connection-editor` as a separate resizable GTK3 window, so `cosmic-comp` tiles it instead of floating it as a dialog ([cosmic-comp#1749](https://github.com/pop-os/cosmic-comp/issues/1749)) and clips its wide right edge in narrow tiles. Toggle floating with `Super+G` or close it with `Super+Q`.

## IME

- **GNOME**: Uses IBus + Mozc (`i18n.inputMethod.type = "ibus"`). Do not use fcitx5 on GNOME (GH-1128).
- **COSMIC**: Uses fcitx5 + Mozc via the COSMIC-only `fcitx5-cosmic` systemd user service while `/etc/xdg/autostart/ibus-daemon.desktop` suppresses `ibus-daemon` autostart. Both IBus and fcitx5 share `~/.config/mozc/config1.db`.

Home Manager generates and syncs `~/.config/mozc/config1.db` from `config/mozc/keymap-msime-customized.txt` via `mozc-config`, so manual GUI keymap import is no longer needed.
Run `mozc-config diff` to inspect local GUI changes against the generated config, or `mozc-config reload` to refresh IBus and `mozc_server`.

## Keyring (oo7)

Desktop sessions use `oo7` (`oo7-daemon` and `oo7-portal`) instead of `gnome-keyring`.
To unlock the keyring automatically when logging in via FIDO2 (`pam_u2f`) or fingerprint without typing a second password, seal the keyring encryption password with `systemd-creds` (TPM2).
This relies on full-disk encryption (LUKS) so offline disk access cannot abuse unpinned TPM2 credentials.

```bash
# Back up legacy gnome-keyring files before first oo7 start
cp --archive ~/.local/share/keyrings ~/.local/share/keyrings.bak

# Seal the keyring password (use the existing login keyring password to migrate legacy entries)
mkdir --parents "${XDG_CONFIG_HOME:-$HOME/.config}/credstore.encrypted"
systemd-ask-password -n | systemd-creds encrypt --user \
	--name=oo7.keyring-encryption-password - \
	"${XDG_CONFIG_HOME:-$HOME/.config}/credstore.encrypted/oo7.keyring-encryption-password"

# After rebooting or re-logging in, confirm oo7 owns org.freedesktop.secrets and is unlocked
busctl --user status org.freedesktop.secrets
busctl --user get-property org.freedesktop.secrets \
	/org/freedesktop/secrets/collection/login \
	org.freedesktop.Secret.Collection Locked
oo7-cli list
```

## KDE

The definition will be recorded in `~/.config/kglobalshortcutsrc`, however editing and managing by hand is a hard thing.

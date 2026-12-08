# NixOS Troubleshooting

## Rename a User in Place

Renaming an existing account with `usermod` keeps the UID, permissions, and dotfiles intact without manual copying.

Run `nixos-rebuild boot` first while the old session and network still work. Moving `$HOME` before building breaks linked Git worktree paths in flake evaluation.

```bash
# 1. In the old user session, pull the renamed config and register the next boot generation
git pull
sudo nixos-rebuild boot --flake ".#$(hostname)" --show-trace

# If root has no password (status L or NP), set one for TTY login
sudo passwd --status root
sudo passwd root
```

Log out of the desktop session, switch to a TTY (`Ctrl+Alt+F3`), and log in as `root`:

```bash
# 2. Stop leftover processes and rename the user and home directory
loginctl terminate-user <old>
pgrep --uid <old> --list-name
usermod --login <new> --home "/home/<new>" --move-home <old>

# Rename the group only if a matching personal group exists (default primary group is users)
getent group <old> && groupmod --new-name <new> <old>
passwd --status <new>

# Remove old Home Manager shell links before rebooting.
# hm-setup-env runs a login shell (`bash -el`), so an old ~/.profile exports stale
# XDG_*_HOME paths pointing at /home/<old> and stalls home-manager-<new>.service.
rm --force "/home/<new>/.profile" "/home/<new>/.bash_profile"

# Update /etc/subuid and /etc/subgid manually if <old> still appears for rootless Podman
grep --with-filename <old> /etc/subuid /etc/subgid

systemctl reboot
```

After logging in as `<new>`:

```bash
# 3. Verify Home Manager and lock root again if a temporary password was set
systemctl status "home-manager-<new>.service"
sudo passwd --lock root

# Repair linked Git worktrees that still store /home/<old> paths
git --git-dir="/home/<new>/repos/<host>/<owner>/<repo>/.git" worktree repair \
	"/home/<new>/repos/<host>/<owner>/<repo>/main"

# Re-enroll fingerprints if fprintd is enabled on this host
fprintd-enroll
sudo rm --recursive --force "/var/lib/fprint/<old>"
```

## Debug a Failed `home-manager-<user>.service`

When `home-manager-<user>.service` fails, old symlinks under `~/.config/environment.d/` and `~/.profile` remain active and can point tools at stale paths.

```bash
# Inspect full activation logs (sudo is required for system service output)
sudo journalctl --unit "home-manager-$USER.service" --boot --no-pager

# If an old ~/.profile or ~/.bash_profile exports stale XDG_*_HOME paths, remove them and retry
rm --force ~/.profile ~/.bash_profile
sudo systemctl restart "home-manager-$USER.service"

# If journal logs show non-ASCII characters as boxes on a TTY, inspect ExecStart and run it with LC_ALL=C
systemctl cat "home-manager-$USER.service" | grep '^ExecStart='
# LC_ALL=C HOME_MANAGER_BACKUP_EXT=backup /nix/store/...-hm-setup-env /nix/store/...-home-manager-generation
```

Log out and log in again after activation succeeds so `systemd --user` picks up the refreshed environment variables.

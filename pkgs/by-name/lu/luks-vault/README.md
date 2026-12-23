# luks-vault (`vault`)

Mini-TUI and CLI wrapper around Linux's built-in LUKS2, `udisksctl`, and `ext4` to create, open, and close encrypted `.luks` container files without third-party FUSE encryption tools.

## Motivation

Live USB sessions share a writable exFAT partition (`/mnt/shared` on Live ISO, `/run/media/$USER/SHARED_DATA` on desktop hosts) that is unencrypted. Storing sensitive notes, recovery keys, or Wi-Fi credentials there needs an encrypted container that:

- Works identically across the Live ISO and regular Linux hosts without depending on OS user accounts or login passwords.
- Uses only OS-standard primitives (`dm-crypt` / LUKS2 + `ext4` + `udisks2`), so containers stay readable on any Linux system even without this wrapper and can later enroll hardware tokens via `systemd-cryptenroll`.
- Opens and closes without `sudo` via `udisksctl`, showing up in Nautilus automatically.

## Usage

```bash
# Open interactive fzf + gum menu (scans /mnt/shared, /run/media/$USER/*, $VAULT_DIR, and CWD)
vault

# Create a new 512 MiB LUKS2 + ext4 container (defaults to /mnt/shared/vault.luks when writable)
# Uses a FIDO2 key (e.g. YubiKey) first when connected, with optional fallback passphrase
vault init --size 512M
vault init --size 512M --password
vault init --size 512M --no-fido2

# Unlock and mount without sudo (tries enrolled FIDO2 keys first, falls back to passphrase)
vault open
vault open /path/to/custom.luks
vault open --password /path/to/custom.luks

# Manage enrolled FIDO2 keys and per-slot labels stored in the LUKS2 header
vault keys
vault keys add /path/to/custom.luks --label fido2-main
vault keys label /path/to/custom.luks --slot 1 --name fido2-backup
vault keys remove /path/to/custom.luks --slot 1

# Unmount, lock, and detach loop device
vault close
vault close --all

# Rename the inner ext4 volume label (defaults to the current file stem)
vault label /path/to/renamed.luks
vault label /path/to/renamed.luks --name custom-label

# Print current container states
vault status
```

## How it works

`vault open` moves a container from left to right. `vault close` reverses the steps.

```mermaid
flowchart LR
    file["vault.luks (locked)"]
    loop["/dev/loopN (attached)"]
    dm["/dev/dm-N (unlocked)"]
    mnt["/run/media/... (open)"]

    file -->|"udisksctl loop-setup"| loop
    loop -->|"udisksctl unlock (dm-crypt / LUKS2)"| dm
    dm -->|"udisksctl mount (ext4)"| mnt

    subgraph init["init only"]
        crypt["cryptsetup luksFormat (LUKS2 header)"]
        bus["busctl -> UDisks2 (ext4 format)"]
    end

    crypt -.-> file
    bus -.-> dm
```

- `udisks2` (`udisksctl`): System storage service that lets normal users attach, unlock, and mount volumes without `sudo`, and makes them show up in Nautilus.
- Loop device (`/dev/loopN`, `losetup`): Linux kernel feature that treats a regular `.luks` file like a disk. `losetup` checks active file-to-loop links.
- `dm-crypt` / LUKS2 (`cryptsetup`): Linux kernel disk encryption (`dm-crypt`) with the standard LUKS2 header format. Unlocking creates a decrypted virtual disk (`/dev/dm-N`). `cryptsetup` initializes headers (`luksFormat`), inspects JSON metadata (`luksDump`), and stores optional key-slot labels as standard LUKS2 tokens (`luks-vault-label`).
- FIDO2 (`systemd-cryptenroll`, `libfido2`): Enrolls hardware keys with PIN and touch (`--fido2-with-client-pin=yes --fido2-with-user-presence=yes`) using standard `systemd-fido2` tokens. When unlocking, `vault` probes plugged-in keys silently (`fido2-assert`), derives the `hmac-secret` for the matching token, and passes it to `udisksctl unlock --key-file` through an in-memory pipe fd so unlocking still needs no `sudo`.
- `ext4` / `busctl`: Standard Linux filesystem created inside `/dev/dm-N`. Because `udisksctl` has no format subcommand, `vault init` calls UDisks2's `Block.Format` D-Bus method through `busctl`.
- `lsblk`: Reads the `/dev/loopN` -> `/dev/dm-N` -> mountpoint tree to detect container state (`locked`, `attached`, `unlocked`, or `open`).

# SSH

Client settings live in [home-manager/ssh.nix](../../home-manager/ssh.nix). NixOS `sshd` settings live in [nixos/configuration.nix](../../nixos/configuration.nix).

Both client and NixOS `sshd` strip classical and `sntrup` KEX from OpenSSH defaults (`-curve25519-*,ecdh-sha2-*,diffie-hellman-*,sntrup*`) so future ML-KEM algorithms apply automatically, and build-time checks fail if resolved defaults are empty or include any non-`mlkem[0-9]+` algorithm. For legacy devices that lack post-quantum KEX, add a host-specific `KexAlgorithms` override in `~/.ssh/config.local` (evaluated before `Host *`).

## Update `known_hosts.local`

`StrictHostKeyChecking yes` stays fail-closed for all hosts, and NixOS hosts serve `ssh-mldsa87-p384` host keys (with `ssh-mldsa44-ed25519` kept temporarily during rollout). Update `~/.ssh/known_hosts.local` after adding a host or rotating host keys:

```bash
# 1. Remove old host keys
ssh-keygen -f ~/.ssh/known_hosts.local -R <host>

# 2. Scan with IPv4 (-4 avoids IPv6 link-local hangs on *.local) and check the fingerprint
#    Compare with `ssh-keygen -lf /etc/ssh/ssh_host_mldsa87_p384_key.pub` on the target host
ssh-keyscan -4 -t mldsa87-p384 <host> | tee /tmp/host.pub | ssh-keygen -lf -

# 3. Append the verified entry and remove the temporary file
cat /tmp/host.pub >> ~/.ssh/known_hosts.local
rm --force /tmp/host.pub
```

To use an interactive prompt instead of `ssh-keyscan`:

```bash
ssh -o StrictHostKeyChecking=ask <host>
```

## Key Roles & Unlocking

On NixOS desktops, `services.yubikey-agent` replaces `SSH_AUTH_SOCK` and serves both SSH login and Git commit signing keys from a connected YubiKey (`yubikey-agent` v0.2.0+). Non-desktop environments (such as WSL or containers) keep Home Manager's `services.ssh-agent` with `IdentityFile ~/.ssh/id_mldsa44_ed25519` and `IdentitiesOnly yes`.

| Role                     | Desktop (`yubikey-agent`)                                  | Non-desktop (`services.ssh-agent`)                                                                     |
| ------------------------ | ---------------------------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| SSH login                | `ssh-mldsa44-ed25519` from YubiKey retired PIV slots       | Local `~/.ssh/id_mldsa44_ed25519` loaded via `unlock-ssh-keys` (`passage` entry `ssh/passphrase`)      |
| Git commit signing       | `ecdsa-sha2-nistp384` auto-selected by `defaultKeyCommand` | Local `~/.ssh/id_ecdsa_p384_signing` loaded via `unlock-ssh-keys` (shares `ssh/passphrase` by default) |
| Secret store (`passage`) | FIDO2 HMAC stub + post-quantum `age`                       | FIDO2 HMAC stub + post-quantum `age` (does not use `ssh-agent`)                                        |

On non-desktop hosts:

```bash
# Load both SSH login and Git signing keys via passage (skips keys already loaded)
unlock-ssh-keys

# Load only the SSH Git signing key (pass --signing-passage-entry if stored separately)
unlock-ssh-keys --signing-only

# Load only the SSH login key (override the default ssh/passphrase entry if needed)
unlock-ssh-keys --login-only --passage-entry ssh/passphrase
```

## User Key (`ssh-mldsa87-p384` / `ssh-mldsa44-ed25519`)

NixOS `sshd` accepts ML-DSA hybrid user keys (`ssh-mldsa87-p384`, plus `ssh-mldsa44-ed25519` during migration) registered in [keys.nix](./keys.nix).

On desktops with `yubikey-agent`, initialize each YubiKey one at a time (with only one key plugged in):

```bash
# Generate retired PIV keys (ssh-mldsa87-p384, ssh-mldsa44-ed25519, ecdsa-sha2-nistp384)
yubikey-agent -setup

# List keys exposed by the active agent
ssh-add -L
```

For software keys on non-desktop hosts:

```bash
# Generate a per-machine ML-DSA hybrid key (matches IdentityFile in home-manager/ssh.nix)
ssh-keygen -t mldsa44-ed25519

# Check local and agent keys when debugging Permission denied
ssh-keygen -lf ~/.ssh/id_mldsa44_ed25519.pub
ssh-add -l
```

## Git Signing Key (`ecdsa-sha2-nistp384`)

Git commit signing uses `ecdsa-sha2-nistp384` until GitHub accepts `ssh-mldsa87-p384` commit signatures. `gpg.ssh.defaultKeyCommand` picks the first `ecdsa-sha2-nistp384` key from `ssh-add -L` so multiple YubiKeys work interchangeably without changing Git config.

GitHub Persistent Commit Signature Verification keeps past commits Verified even after rotating or deleting old signing keys:

- <https://blog.github.com/changelog/2024-11-12-persistent-commit-signature-verification-now-in-public-preview/>
- <https://github.com/kachick/times_kachick/issues/252>

Keep only active public keys in [signing-keys.nix](./signing-keys.nix) and remove retired keys on rotation so old keys are not trusted for new commits locally.

```bash
# Register each ecdsa-sha2-nistp384 key as a GitHub Signing Key and list it in config/ssh/signing-keys.nix
ssh-add -L | awk '$1 == "ecdsa-sha2-nistp384"'
```

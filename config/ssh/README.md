# SSH

Client settings live in [home-manager/ssh.nix](../../home-manager/ssh.nix). NixOS `sshd` settings live in [nixos/configuration.nix](../../nixos/configuration.nix).

Both client and NixOS `sshd` strip classical and `sntrup` KEX from OpenSSH defaults (`-curve25519-*,ecdh-sha2-*,diffie-hellman-*,sntrup*`) so future ML-KEM algorithms apply automatically, and build-time checks fail if resolved defaults are empty or include any non-`mlkem[0-9]+` algorithm. For legacy devices that lack post-quantum KEX, add a host-specific `KexAlgorithms` override in `~/.ssh/config.local` (evaluated before `Host *`).

## Update `known_hosts.local`

`StrictHostKeyChecking yes` stays fail-closed for all hosts, and NixOS hosts serve only `ssh-mldsa44-ed25519` host keys. Update `~/.ssh/known_hosts.local` after adding a host or rotating host keys:

```bash
# 1. Remove old host keys
ssh-keygen -f ~/.ssh/known_hosts.local -R <host>

# 2. Scan with IPv4 (-4 avoids IPv6 link-local hangs on *.local) and check the fingerprint
#    Compare with `ssh-keygen -lf /etc/ssh/ssh_host_mldsa44_ed25519_key.pub` on the target host
ssh-keyscan -4 -t mldsa44-ed25519 <host> | tee /tmp/host.pub | ssh-keygen -lf -

# 3. Append the verified entry and remove the temporary file
cat /tmp/host.pub >> ~/.ssh/known_hosts.local
rm --force /tmp/host.pub
```

To use an interactive prompt instead of `ssh-keyscan`:

```bash
ssh -o StrictHostKeyChecking=ask <host>
```

## Key Roles & Unlocking

`Host *` pins `IdentityFile ~/.ssh/id_mldsa44_ed25519` with `IdentitiesOnly yes`, so Git signing keys loaded into `ssh-agent` are never sent to remote SSH hosts.

| Role                     | Key / Storage                                             | Unlock & Cache                                                                                            |
| ------------------------ | --------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| SSH login                | Local `ssh-mldsa44-ed25519` (`~/.ssh/id_mldsa44_ed25519`) | `unlock-ssh-keys` via `passage` (`ssh/passphrase`) or first `ssh` prompt; `ssh-agent` caches up to 7 days |
| Git commit signing       | Hardware token PIV (`ecdsa-sha2-nistp384` via PKCS#11)    | `unlock-ssh-keys` (prompts for PIV PIN; reload after boot, sleep, or replug)                              |
| Secret store (`passage`) | FIDO2 HMAC stub + post-quantum `age`                      | Touch hardware token on `passage` access (does not use `ssh-agent`)                                       |

```bash
# Reload PIV signing key and load the SSH login key via passage (skips passage if already loaded)
unlock-ssh-keys

# Reload only the hardware token PIV signing key
unlock-ssh-keys --signing-only

# Load only the SSH login key (override the default ssh/passphrase entry if needed)
unlock-ssh-keys --login-only --passage-entry ssh/passphrase
```

## User Key (`ssh-mldsa44-ed25519`)

NixOS `sshd` accepts only `ssh-mldsa44-ed25519` user keys registered in [keys.nix](./keys.nix):

```bash
# Generate a per-machine ML-DSA hybrid key (matches IdentityFile in home-manager/ssh.nix)
ssh-keygen -t mldsa44-ed25519

# Check local and agent keys when debugging Permission denied
ssh-keygen -lf ~/.ssh/id_mldsa44_ed25519.pub
ssh-add -l
```

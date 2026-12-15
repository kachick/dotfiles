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

| Role                     | Key / Storage                                                | Unlock & Cache                                                                                                      |
| ------------------------ | ------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------- |
| SSH login                | Local `ssh-mldsa44-ed25519` (`~/.ssh/id_mldsa44_ed25519`)    | `unlock-ssh-keys` via `passage` (`ssh/passphrase`) or first `ssh` prompt; `ssh-agent` caches up to 7 days           |
| Git commit signing       | Local `ecdsa-sha2-nistp384` (`~/.ssh/id_ecdsa_p384_signing`) | `unlock-ssh-keys` via `passage` (shares `ssh/passphrase` by default for one FIDO2 touch); `ssh-agent` caches 7 days |
| Secret store (`passage`) | FIDO2 HMAC stub + post-quantum `age`                         | Touch hardware token on `passage` access (does not use `ssh-agent`)                                                 |

```bash
# Load both SSH login and Git signing keys via passage (skips keys already loaded)
unlock-ssh-keys

# Load only the SSH Git signing key (pass --signing-passage-entry if stored separately)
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

## Git Signing Key (`ecdsa-sha2-nistp384`)

Git commit signing uses a separate per-host `ecdsa-sha2-nistp384` software key until GitHub accepts `ssh-mldsa44-ed25519` commit signatures. Because `Host *` pins `IdentityFile ~/.ssh/id_mldsa44_ed25519` with `IdentitiesOnly yes`, this signing key is never offered for SSH login.

GitHub Persistent Commit Signature Verification keeps past commits Verified even after rotating or deleting old signing keys:

- <https://blog.github.com/changelog/2024-11-12-persistent-commit-signature-verification-now-in-public-preview/>
- <https://github.com/kachick/times_kachick/issues/252>

Keep retired public keys in [signing-keys.nix](./signing-keys.nix) so local `git verify-commit` and `git log --show-signature` also verify older commits.

```bash
# Generate a per-machine P-384 signing key (use the ssh/passphrase passphrase for single-touch unlock)
ssh-keygen -t ecdsa -b 384 -f ~/.ssh/id_ecdsa_p384_signing

# Register the public key as a GitHub Signing Key and append it to config/ssh/signing-keys.nix
cat ~/.ssh/id_ecdsa_p384_signing.pub
```

For optional one-off Git signing directly from a YubiKey PIV slot:

```bash
# Load the PIV key (disable askpass so PIV PIN prompts stay interactive)
SSH_ASKPASS_REQUIRE=never ssh-add -s ~/.local/share/pkcs11/libykcs11.so

# Sign a commit with a specific PIV public key from config/ssh/signing-keys.nix
git -c user.signingkey="key::ecdsa-sha2-nistp384 ..." commit

# Unload the PIV module when done
ssh-add -e ~/.local/share/pkcs11/libykcs11.so
```

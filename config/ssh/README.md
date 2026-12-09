# SSH

Client settings live in [home-manager/ssh.nix](../../home-manager/ssh.nix) and [home-manager/ssh-askpass.nix](../../home-manager/ssh-askpass.nix). NixOS `sshd` settings live in [nixos/configuration.nix](../../nixos/configuration.nix).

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

To use an interactive prompt instead of `ssh-keyscan`, disable `SSH_ASKPASS_REQUIRE=force` because `ssh-ask-pass` rejects non-passphrase prompts:

```bash
SSH_ASKPASS_REQUIRE=never ssh -o StrictHostKeyChecking=ask <host>
```

## User Key (`ssh-mldsa44-ed25519`)

NixOS `sshd` accepts only `ssh-mldsa44-ed25519` user keys registered in [keys.nix](./keys.nix):

```bash
# Generate a per-machine ML-DSA hybrid key (matches SSH_ASKPASS keyPath)
ssh-keygen -t mldsa44-ed25519

# Check local and agent keys when debugging Permission denied
ssh-keygen -lf ~/.ssh/id_mldsa44_ed25519.pub
ssh-add -l
```

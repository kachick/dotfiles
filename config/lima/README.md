# Lima

Linked to `~/.lima/` via [home-manager/vm-host.nix](../../home-manager/vm-host.nix).

`docker-nix` follows the Tier A sandbox model (untrusted code containment): no host directories are mounted by default (`mounts: []`).

## Base Environment

```bash
# Create clean base image without mounting host directories
limactl start --name=docker-nix-clean template:docker-nix
limactl stop docker-nix-clean
rm -rf ~/.lima/docker-nix-clean/sock # Avoid permission warnings in clones

# Clone daily instance (autostarts with user session)
limactl clone docker-nix-clean docker-nix --start
limactl shell docker-nix docker run --rm hello-world
```

## Disposable Sandbox

```bash
INSTANCE="sandbox-$(head -c 16 /dev/urandom | sha256sum | cut -c1-4)"

# Mount only the target directory read-only by default (do not mix --mount with --mount-only)
limactl clone docker-nix-clean "$INSTANCE" --mount-only . --start

# Or mount a dedicated working directory writable when edits are needed
limactl clone docker-nix-clean "$INSTANCE" --mount-only .:w --start

lima --instance "$INSTANCE"
limactl delete -f "$INSTANCE"
```

## Windows Guest

See [windows-11.yaml](https://github.com/lima-vm/lima/blob/master/templates/windows-11.yaml).\
For `windows-11` instead of `windows-2025`, manually download the English ISO from [Microsoft](https://www.microsoft.com/en-us/software-download/windows11).

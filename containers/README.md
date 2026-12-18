# Containers

Base image (`ghcr.io/kachick/ubuntu-26.04-systemd`) is maintained in [kachick/containers](https://github.com/kachick/containers).
[layered-image.nix](./layered-image.nix) layers the Nix store closure and Home Manager configuration (`visitor@container`) on top of that Ubuntu + systemd base image using `dockerTools.buildLayeredImage`.

## Image Composition (`layered-image.nix`)

```mermaid
flowchart TD
    subgraph Inputs ["Flake Inputs & Configs"]
        base_json["base-image.json (ghcr.io/kachick/ubuntu-26.04-systemd)"]
        hm_cfg["homeConfigurations.visitor@container (activationPackage)"]
        nix_cfg["nixos/nix.nix + container overrides (sandbox = false, extra-trusted-users = visitor)"]
        sys_cfg["pkgs.nix / glibcLocales / corePackages / config/{containers,tailscaled}"]
    end

    subgraph Image ["dockerTools.buildLayeredImage (home:latest)"]
        base_layers["Base Layers: Ubuntu 26.04 FHS (/bin, /usr, /lib, /etc) & PID 1 systemd --system"]
        store_layers["Nix Store Layers (maxLayers = 100, includeNixDB = true): /nix/store & /nix/var/nix/db (extraCommands strips top-level /bin, /etc, /usr symlinks)"]

        subgraph FakeRoot ["Top Customization Layer (fakeRootCommands)"]
            passwd["/etc/passwd & /etc/group: extract_from_base + nixbld1..32, dynamic visitor UID/GID chown"]
            daemon["Nix Daemon: /etc/nix/nix.conf, nix-daemon.{service,socket}, /nix/var/nix/profiles/default"]
            sys_etc["System Config: /usr/lib/locale/locale-archive, /etc/containers/policy.json, tailscaled.service"]
            hm_state["Home Manager (/home/visitor): .nix-profile -> home-path, cp home-files (u+w), dot-writable-sync -> ~/.config"]
        end
    end

    base_json -->|"dockerTools.pullImage"| base_layers
    base_layers -->|"extract_from_base etc/{passwd,group}"| passwd
    hm_cfg --> store_layers
    sys_cfg --> store_layers
    nix_cfg --> daemon
    sys_cfg --> daemon
    sys_cfg --> sys_etc
    hm_cfg --> hm_state
```

## Build, Distribution & Runtime Workflow

```mermaid
flowchart TD
    subgraph Update ["1. Base Image Update"]
        upd["nix run .#container-layered.passthru.updateScript (skopeo + nix-prefetch-docker)"] --> base_json["containers/base-image.json"]
    end

    subgraph Build ["2. Build & Distribution"]
        base_json --> flake_pkg[".#container-layered"]
        flake_pkg -->|"dot-task container-build (.passthru.stream | podman load)"| local_img["localhost/home:latest"]
        flake_pkg -->|"CI: .github/workflows/container.yml (push if RootFS.Layers changed)"| ghcr_img["ghcr.io/kachick/home:<tag>"]
    end

    subgraph Runtime ["3. Podman Runtime (container-sandbox / container-test)"]
        local_img -->|"--local (default)"| podman_run["podman run --detach --rm --network=none (PID 1: systemd --system -> nix-daemon.socket)"]
        ghcr_img -->|"--ghcr <TAG> / task container:ghcr"| podman_run

        podman_run -->|"dot-task container-test"| smoke["Smoke Tests (podman exec --user=visitor): PATH (fd), no setlocale warnings, LANG=ja_JP.UTF-8, nix store info --store daemon"]
        podman_run -->|"nix run .#container-sandbox"| shell["Login Shell (podman exec --user=visitor): /home/visitor/.nix-profile/bin/bash --login"]

        live_mount["Host Repo (--live): mounted ro at /workspace/dotfiles (nested .env* and key files masked with /dev/null)"] -.->|"nix run /workspace/dotfiles#home-manager -- switch --flake /workspace/dotfiles#visitor@container"| shell
    end
```

## Build and test locally

```bash
# Update base image digest and hash in base-image.json
nix run .#container-layered.passthru.updateScript

# Build and stream-load into podman
task container:build

# Or build the compressed tarball and load with progress
nix build .#container-layered
pv result | podman load

# Run smoke tests
task container:test

# Build if needed and start an interactive login shell
task container:local

# Start with the current repo mounted read-only at /workspace/dotfiles (offline by default)
nix run .#container-sandbox -- --live

# Enable container networking when fetching inputs inside the container
nix run .#container-sandbox -- --live --allow-net

# Run a one-off command inside the container
nix run .#container-sandbox -- -- /home/visitor/.nix-profile/bin/bash -lc 'la'
```

`container-sandbox` follows the Tier A sandbox model: containers run with `--network=none` by default, and `--live` recursively masks `.env*` (except sample templates) and common key files with `/dev/null:ro`.

[config/containers/policy.json](../config/containers/policy.json) defaults to `reject` and allows only local transports plus explicit registries (`docker.io/library`, `ghcr.io/kachick`, `public.ecr.aws`).

Inside a `--live` shell, apply working tree changes without rebuilding the image:

```bash
nix run /workspace/dotfiles#home-manager -- switch --flake /workspace/dotfiles#visitor@container
```

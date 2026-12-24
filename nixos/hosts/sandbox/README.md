# MicroVM Sandbox

Lightweight, volatile NixOS microvm built with [microvm.nix](https://github.com/microvm-nix/microvm.nix) and QEMU.

Follows the Tier A sandbox model (untrusted code containment): outbound networking is blocked by default (`restrict=on`, keeping host-to-guest SSH only), and no host working directories are mounted unless requested.

```bash
# Interactive TUI menu (inspect instances, ssh, up, down, console)
nix run .#microvm-sandbox

# Foreground serial console (autologin as visitor, offline by default)
nix run .#microvm-sandbox -- console
nix run .#microvm-sandbox -- console --allow-net

# Background instances over SSH (per-instance ephemeral key, plus config/ssh/keys.nix)
nix run .#microvm-sandbox -- up test-1
nix run .#microvm-sandbox -- up --mount "$PWD" --read-only inspect-1
nix run .#microvm-sandbox -- up --mount "$PWD" work-1
nix run .#microvm-sandbox -- up --mount "$PWD" --allow-net net-1
nix run .#microvm-sandbox -- status
nix run .#microvm-sandbox -- exec test-1 -- hostname
nix run .#microvm-sandbox -- exec -- hostname # Pick a running instance with fzf
nix run .#microvm-sandbox -- ssh              # Pick a running instance with fzf
nix run .#microvm-sandbox -- ssh test-1
nix run .#microvm-sandbox -- down # Pick an instance with fzf
nix run .#microvm-sandbox -- down test-1
nix run .#microvm-sandbox -- down --all
```

- By default, no host working directory is mounted and SLiRP runs with `restrict=on` so guest code cannot reach host `127.0.0.1`, LAN, or Tailscale.
- Add `--mount <DIR>` (with optional `--read-only`) to expose a single directory at `/home/visitor/workspace`. `--plain` is kept as a no-op for compatibility.
- Add `--allow-net` only when outbound network access is needed. It removes `restrict=on` and allows guest traffic to host `127.0.0.1`, LAN, and Tailscale (`100.64.0.0/10`), not just the internet. QEMU SLiRP has no destination CIDR filter, `sandbox-host-dns` needs host port `5354`, and guest `visitor` has passwordless `sudo-rs`, so guest firewall rules cannot enforce a security boundary.
- `/nix/store` uses a volatile `tmpfs` overlay (`2G`) and resets on shutdown.
- Background instances generate a per-instance `ssh-mldsa44-ed25519` keypair under `$XDG_RUNTIME_DIR/microvm-sandbox/<NAME>` (`0700`) and pass only the public key to the guest via a read-only 9p share (`ssh-auth`). `config/ssh/keys.nix` stays accepted as well.

## Architecture (`default.nix`)

```mermaid
flowchart TD
    subgraph Host ["Host Machine"]
        host_store["/nix/store (ro)"]
        host_sw["/run/current-system/sw (ro)"]
        host_ws["Optional --mount DIR (ro or rw)"]
        host_dns["Host DNS Proxy (:5354, --allow-net only)"]
        host_ssh["ssh client + ssh-agent (config/ssh/keys.nix)"]
    end

    subgraph Guest ["QEMU MicroVM (sandbox, 4 vCPU, 4G RAM, SLiRP restrict=on by default)"]
        ro_store["/nix/.ro-store (9p) + /nix/.rw-store (2G tmpfs) -> /nix/store"]
        guest_sw["/run/host-system-sw (9p, appended to PATH)"]
        guest_ws["/home/visitor/workspace (9p, optional)"]

        subgraph Boot ["Systemd Boot Order"]
            uid["sync-user-uid.service (match guest UID to workspace)"]
            hm["home-manager-visitor.service (ephemeral + dev + containers)"]
            sshd["sshd.service (PasswordAuthentication=no, keys.nix)"]
            getty["serial-getty@ (autologin visitor)"]
            dns["sandbox-host-dns.service (DNAT gw:53 -> gw:5354 if open)"]
        end
    end

    host_store -->|"9p ro-store"| ro_store
    host_sw -->|"9p host-sw"| guest_sw
    host_ws -.->|"9p workspace (--mount)"| guest_ws
    uid --> hm
    hm --> sshd
    hm --> getty
    host_ssh -->|"hostfwd 127.0.0.1:<PORT> -> :22"| sshd
    dns -.->|"probe & forward"| host_dns
```

## CLI & Lifecycle (`nixos/hosts/sandbox/microvm-sandbox`)

```mermaid
flowchart TD
    cli["microvm-sandbox (package.nix -> buildGo127Module)"]

    cli -->|"console [--allow-net]"| fg["Patch restrict=on by default & run declaredRunner (foreground stdio)"]

    cli -->|"up [--mount DIR] [--read-only] [--allow-net] <NAME>"| up["Patch microvm-run (hostname, restrict=on, port) & pick free port (2221-2320)"]
    up --> state["$XDG_RUNTIME_DIR/microvm-sandbox/<NAME>/{microvm-run,qemu.pid,ssh.port,console.log}"]
    state -->|"QEMU -daemonize + hostfwd"| wait["Poll SSH banner (timeout 30s)"]

    cli -->|"exec [NAME] -- <CMD>"| exec_cmd["ssh -o BatchMode=yes -o ControlPath=<stateDir>/ssh.sock visitor@127.0.0.1 -- <CMD>"]
    cli -->|"ssh [NAME]"| ssh_cmd["Interactive ssh -o ControlPath=<stateDir>/ssh.sock visitor@127.0.0.1"]
    cli -->|"status"| status_cmd["Read qemu.pid & ssh.port under state dir"]
    cli -->|"down [NAME|--all]"| down_cmd["SIGTERM -> SIGKILL QEMU & remove state dir"]

    state -.-> exec_cmd
    state -.-> ssh_cmd
    state -.-> status_cmd
    state -.-> down_cmd
```

## Why not nixos-shell?

Evaluated [nixos-shell](https://github.com/Mic92/nixos-shell) as of 2026-11. Revisit if these points change:

- Broken on `nixos-unstable`: `2.2.0` in nixpkgs references removed `boot.initrd.systemd.enable`, and `main` fails to replace `--cache=always` in `run-nixos-vm` after the `run-virtiofsd-qemu` change.
- Depends directly on `qemu-vm.nix` runner script text, so upstream `nixpkgs` updates break it easily.
- Defaults to root autologin, full `$HOME` mount, and `.qcow2` disk files in the working directory instead of a volatile, scoped sandbox.
- Existing desktop host configs hit host-specific checks like `zswap` without extra overrides.

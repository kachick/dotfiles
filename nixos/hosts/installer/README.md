# Recovery Live ISO (`installer`)

Volatile NixOS desktop Live ISO for recovery and installation. Built in CI without unfree AI model weights so the ISO stays safe to distribute publicly while still supporting offline translation and shared storage from a `loopboot-usb` drive.

## `loopboot-usb` Setup

```bash
# List removable USB devices
sudo loopboot-usb devices

# Initialize a USB drive with a 16G LOOP_ISO partition and remaining space as SHARED_DATA (erases existing data)
sudo loopboot-usb init --device /dev/sdX --iso-size 16G --shared --unmount

# Build the ISO locally, copy to LOOP_ISO, and remove the ISO store path right away
task nixos:iso

# Or copy an optional local PLaMo GGUF onto SHARED_DATA
find ~/.cache -name '*plamo-3-translate-0.8b*.gguf' \
	-exec cp --dereference {} "/run/media/${USER}/SHARED_DATA/" \;
sync

# Fallback: copy a CI-built ISO downloaded from GitHub Actions instead of building locally
cp ~/Downloads/nixos-*.iso "/run/media/${USER}/LOOP_ISO/ISOs/"
sync

# Later: update only BOOTX64.EFI and grub.cfg on p1 without touching /ISOs or SHARED_DATA
sudo loopboot-usb update --device /dev/sdX
```

### Optional Rescue ISOs (`loopback.cfg`-Compatible)

`loopboot-usb` scans `/ISOs/*.iso` on `LOOP_ISO` (exFAT by default) and boots Linux ISOs that ship `/boot/grub/loopback.cfg` or `/boot/grub2/loopback.cfg`. Place any extra `loopback.cfg`-compatible rescue ISO into `/run/media/${USER}/LOOP_ISO/ISOs/` after verifying its checksum.

## Boot and Storage Flow

```mermaid
flowchart TD
    subgraph USB ["USB Stick (GPT)"]
        efi_part["p1: LOOP_EFI (FAT32, BOOTX64.EFI + grub.cfg)"]
        iso_part["p2: LOOP_ISO (exFAT, /ISOs/nixos-*.iso)"]
        shared_part["p3: SHARED_DATA (exFAT, everyday + Live rw)"]
    end

    direct["Direct-burn USB or VM"] -->|"no findiso="| stage1_iso

    iso_part -->|"GRUB loopback.cfg sets findiso="| finder

    subgraph Initrd ["Stage 1 (systemd initrd)"]
        finder["loopback-iso-finder.service (ConditionKernelCommandLine=findiso)"]
        host_mnt["/run/loopback-host (ro)"]
        loop_dev["losetup --read-only --partscan"]
        stage1_iso["sysroot-iso.mount (/dev/disk/by-label/nixos-*)"]
        overlay["/nix/.ro-store (squashfs) + /nix/.rw-store (tmpfs) -> /nix/store"]
    end

    finder -->|"mount p2 ro"| host_mnt
    host_mnt --> loop_dev
    loop_dev --> stage1_iso
    stage1_iso --> overlay

    subgraph Session ["Live User Session (nixos, auto-login, tmpfs home)"]
        shared_mnt["/mnt/shared (rw, x-systemd.automount)"]
        autostart["llama-plamo-offline-autostart.service (ConditionPathExistsGlob)"]
        plamo_svc["llama-plamo.service (start-llama-plamo)"]
        offline_srv["llama-server --model (offline)"]
        online_srv["plamo ensure-model + llama-server --model (verified download into tmpfs)"]
        manual["Manual: plamo start"]
    end

    overlay --> shared_mnt
    shared_part -->|"LABEL=SHARED_DATA"| shared_mnt
    shared_mnt -.->|"check local GGUF"| autostart
    host_mnt -.->|"fallback GGUF lookup"| autostart
    autostart -->|"GGUF exists -> systemctl start"| plamo_svc
    manual --> plamo_svc
    plamo_svc -->|"GGUF found"| offline_srv
    plamo_svc -->|"no local GGUF"| online_srv
```

- All writes under `/` and `/home/nixos` live in RAM (`tmpfs`) and vanish on shutdown.
- NixOS Live ISO kernels are unsigned, so turn Secure Boot off in UEFI before booting this ISO (and turn it back on after setup); when GRUB boots under Secure Boot, `loopback.cfg` displays a notice and a UEFI Firmware Setup entry.
- `LOOP_ISO` stays read-only at `/run/loopback-host` during Live boots to protect the mounted ISO, while `SHARED_DATA` mounts read-write at `/mnt/shared` for general files and local GGUF models.
- `loopback-iso-finder.service` is skipped on direct-burn USBs and VMs because `findiso` is absent from `/proc/cmdline`.
- Without a local GGUF on `/mnt/shared` or `/run/loopback-host`, `llama-plamo` does not auto-start to avoid filling `tmpfs`, while manual `plamo start` falls back to `plamo ensure-model` (pinned commit + SHA-256 verification).

## Local VM Verification

Test `loopboot-usb` loopback boot locally in QEMU + OVMF instead of writing a physical USB stick (kept out of CI to avoid heavy VM runs):

- Build a 6 GiB GPT raw image with `p1` (`LOOP_EFI`, FAT32 via `mkfs.fat` + `mcopy` with `BOOTX64.EFI` and `loopboot-usb render-grub-cfg`) and `p2` (`LOOP_ISO`, exFAT via `mkfs.exfat`).
- Because the ISO is larger than the 4 GiB FAT32 limit and exFAT has no rootless copy tool like `mcopy`, fill `p2` by booting the ISO once in QEMU (`plymouth.enable=0 console=ttyS0,115200n8`) with `virtio-9p` mounts and copying `ISOs/*.iso` onto `p2`.
- Boot the virtual USB read-only over UEFI (`-drive if=pflash,format=raw,readonly=on,file=/run/current-system/sw/share/qemu/edk2-x86_64-code.fd`) and attach it via `-device qemu-xhci -device usb-storage,drive=usb0` so stage 1 sees `/dev/sda*` like real hardware.
- Drive GRUB menus over the QEMU monitor (`sendkey` / `screendump`) and verify Live boot via forwarded SSH (`hostfwd=tcp:127.0.0.1:<port>-:22`).
- Inspect initrd modules without booting via `zstd -dc <initrd> | cpio -t`.

# loopboot-usb

Minimal UEFI-only USB builder for booting `loopback.cfg`-compatible Linux ISOs from `/ISOs/*.iso`.

## Motivation

Existing multiboot USB tools often ship prebuilt EFI/GRUB binaries in git and add large distro-specific config trees, Legacy BIOS loaders, and Windows boot helpers.
This tool narrows the scope to a single workflow:

- Generate `BOOTX64.EFI` from `nixpkgs`'s `grub2_efi` (`grub-mkstandalone`) at Nix build time with bundled PlemolJP fonts and switchable GRUB themes (`one-light` default, `github-light`, `iceberg-dark`) with zero committed prebuilt binaries.
- Create a GPT USB stick with a FAT32 EFI partition (`LOOP_EFI`), an `exfat` (default) or `ext4` ISO partition (`LOOP_ISO`), and an optional 3rd `exfat` partition (`SHARED_DATA`).
- Scan `/ISOs/*.iso` on the data partition and chain into each ISO's `/boot/grub/loopback.cfg` (or `/boot/grub2/loopback.cfg`).

## Non-Goals

- Legacy BIOS booting
- Windows ISOs or non-`loopback.cfg` Linux ISOs
- Secure Boot shim / MOK signing (turn Secure Boot off temporarily in UEFI when booting unsigned recovery ISOs)

## Usage

```bash
# List removable USB disks
sudo loopboot-usb devices

# Initialize a USB drive with a 16 GiB exFAT ISO partition and remaining space as SHARED_DATA
# Pass --unmount if the desktop auto-mounted partitions on the target USB stick
sudo loopboot-usb init --device /dev/sdX --iso-size 16G --shared --unmount

# Update only BOOTX64.EFI and grub.cfg on p1 without touching /ISOs or SHARED_DATA
sudo loopboot-usb update --device /dev/sdX

# Inspect the generated GRUB configuration
loopboot-usb render-grub-cfg --data-label LOOP_ISO
```

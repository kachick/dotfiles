{
  # Attest boot integrity to the user on Plymouth before FIDO2 unlock.
  # Enroll on each host with SHA-256 bank, PCR 0 (UEFI firmware), and PCR 7 (Secure Boot state/keys):
  #   sudo tpm2-totp --banks=SHA256 --pcrs=0,7 --label=TPM2-TOTP-<host> generate
  # (Use `generate`, not `init`: nixpkgs ships v0.3.0, while `init`/`show` only exist on unreleased master.
  #  tpm2-totp links libqrencode in nixpkgs and prints the QR code directly.
  #  Run `sudo tpm2-totp clean` before re-running after BIOS updates, or pass `--password` to use `reseal`.)
  # No TCTI flag is needed by default: libtss2-tctildr falls back to device:/dev/tpmrm0
  # when tpm2-abrmd is not running. Pass `--tcti=device:/dev/tpmrm0` (or `TPM2TOTP_TCTI`,
  # not `TPM2TOOLS_TCTI`, which only tpm2-tools reads) only to override abrmd or pick another device.
  # Avoid PCR 4 here because NixOS kernel/bootloader updates change it on every rebuild;
  # Lanzaboote (Secure Boot) covers kernel/initrd integrity instead.
  boot.plymouth.tpm2-totp.enable = true;
}

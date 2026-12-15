{
  # Attest boot integrity to the user on Plymouth before FIDO2 unlock.
  # Enroll on each host with SHA-256 bank, PCR 0 (UEFI firmware), and PCR 7 (Secure Boot state/keys):
  #   sudo tpm2-totp --banks=SHA256 --pcrs=0,7 --label=TPM2-TOTP-<host> generate
  # (tpm2-totp links libqrencode in nixpkgs and prints the QR code directly.
  #  Run `sudo tpm2-totp clean` before re-running after BIOS updates, or pass `--password` to use `reseal`.)
  # Avoid PCR 4 here because NixOS kernel/bootloader updates change it on every rebuild;
  # Lanzaboote (Secure Boot) covers kernel/initrd integrity instead.
  boot.plymouth.tpm2-totp.enable = true;
}

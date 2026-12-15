{ lib, outputs, ... }:
{
  imports = [
    ../configuration.nix
    outputs.nixosModules.home-manager
    ../desktop
  ];

  # Use Plymouth and quiet boot so systemd stage 1 logs do not collide with
  # LUKS passphrase prompts on the console.
  boot = {
    plymouth.enable = lib.mkDefault true;
    consoleLogLevel = lib.mkDefault 3;
    kernelParams = [
      "quiet"
      "udev.log_level=3"
      "rd.udev.log_level=3"
      "systemd.show_status=auto"
    ];

    # The libcryptsetup FIDO2 token plugin asks for the PIN before checking that a
    # token is plugged in, so `token-timeout` never falls back to the passphrase.
    # systemd's built-in FIDO2 path checks for the device first.
    # https://github.com/systemd/systemd/blob/v262.2/src/cryptsetup/cryptsetup-tokens/luks2-fido2.c#L42-L44
    # https://github.com/systemd/systemd/blob/v262.2/src/shared/cryptsetup-fido2.c#L76-L89
    # Revisit this when enrolling TPM2, since it also disables the TPM2 token plugin.
    # Use a template drop-in to cover every volume; `managerEnvironment` does not reach services.
    initrd.systemd.services."systemd-cryptsetup@" = {
      overrideStrategy = "asDropin";
      environment.SYSTEMD_CRYPTSETUP_USE_TOKEN_MODULE = "0";
    };

    # Default bootloader for desktop systems
    loader.systemd-boot = {
      enable = lib.mkDefault true;
      consoleMode = lib.mkDefault "auto";
      editor = false;
      memtest86.enable = true;
    };
  };

  _module.args.overlays = [ outputs.overlays.default ];
}

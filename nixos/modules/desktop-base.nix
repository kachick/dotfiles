{
  config,
  lib,
  pkgs,
  outputs,
  ...
}:
let
  # Derive from upstream bgrt with a larger font and higher message placement
  # so tpm2-totp codes and LUKS/FIDO2 prompts stay readable instead of tiny
  # 12pt text at the bottom edge of high-resolution displays.
  bgrtLargeTheme = pkgs.runCommand "plymouth-bgrt-large-theme" { } ''
    mkdir -p "$out/share/plymouth/themes/bgrt-large"
    sed \
      -e 's/^Name=BGRT$/Name=BGRT Large/' \
      -e 's/^Font=.*/Font=DejaVu Sans 24/' \
      -e 's/^VerticalAlignment=.*/VerticalAlignment=.58/' \
      "${config.boot.plymouth.package}/share/plymouth/themes/bgrt/bgrt.plymouth" \
      > "$out/share/plymouth/themes/bgrt-large/bgrt-large.plymouth"
  '';
in
{
  imports = [
    ../configuration.nix
    outputs.nixosModules.home-manager
    ../desktop
  ];

  # Use Plymouth and quiet boot so systemd stage 1 logs do not collide with
  # LUKS passphrase prompts on the console.
  boot = {
    plymouth = {
      enable = lib.mkDefault true;
      theme = lib.mkDefault "bgrt-large";
      themePackages = [ bgrtLargeTheme ];
    };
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
      # Avoid "auto": switching UEFI console modes triggers multi-second monitor
      # re-syncs that eat into the 5s boot timeout and delay Plymouth, while
      # still picking small text on 4K displays.
      consoleMode = lib.mkDefault "keep";
      editor = false;
      memtest86.enable = true;
    };
  };

  _module.args.overlays = [ outputs.overlays.default ];
}

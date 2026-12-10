{ lib, pkgs, ... }:
{
  # networking.wireless.enable = true; # Enables wireless support via wpa_supplicant. Bascically prefer networkmanager, enable this if unstable

  services.udev = {
    enable = true;
    # Settings keyremap in raw layer than X. See GH-784 and GH-963 for background. And see https://github.com/kachick/dotfiles/wiki/Key-Remapper for the guide
    #
    # - Specify hardware names even if `evdev:input:*` working for mostcase. I should care both US and JIS layout
    # - You can get the devicename, scancode and keycode with evtest. So kill keyremappers and run `evtest` with no arguments. Interactively choose the device
    extraHwdb = lib.mkBefore ''
      evdev:name:Topre REALFORCE 87 US:*
        KEYBOARD_KEY_70039=leftctrl # original: capslock

      evdev:name:Lenovo ThinkPad Compact USB Keyboard with TrackPoint:* # Both US and JIS have same name
        KEYBOARD_KEY_70039=leftctrl # original: capslock, Both US and JIS have same keycode for capslock
        KEYBOARD_KEY_70088=henkan # original: KATAKANAHIRAGANA, guessing US does not have this code, fix me with specifying vendor and product id if required

      evdev:name:Lenovo Wireless KB Keyboard:* # JIS
        KEYBOARD_KEY_70039=leftctrl # original: capslock
    '';

    # Override ccid's 92_pcscd_ccid.rules (power/control=auto) for YubiKeys so USB
    # autosuspend does not trigger LIBUSB_ERROR_PIPE stalls on PIV touch.
    # Limit to Yubico (1050) rather than all CCID devices to avoid high idle draw on NFC readers.
    extraRules = ''
      ACTION=="add|bind|change", SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ATTR{idVendor}=="1050", TEST=="power/control", ATTR{power/control}="on"
    '';
  };

  # http://www.sane-project.org/sane-mfgs.html#Z-EPSON
  # Apple AirScan supported devices: https://support.apple.com/ja-jp/HT201311
  hardware.sane = {
    enable = true;
    extraBackends = [ pkgs.sane-airscan ];
  };
}

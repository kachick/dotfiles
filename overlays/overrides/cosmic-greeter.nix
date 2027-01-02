{ prev }:

# Show the active PAM prompt label (such as PIN vs Password) above the input box,
# automatically restart PAM when a new /dev/hidraw* device (such as a FIDO2 hardware
# token) is plugged in while the input is empty, and allow Escape to restart PAM manually.
# Drop once upstream supports re-triggering PAM on late hardware token insertion
# (https://github.com/pop-os/cosmic-greeter/issues/31).
prev.cosmic-greeter.overrideAttrs (old: {
  patches = (old.patches or [ ]) ++ [
    ../patches/cosmic-greeter-retrigger-pam-on-hidraw-and-show-prompt.patch
  ];
})

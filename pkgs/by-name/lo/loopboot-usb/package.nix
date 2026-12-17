{
  buildGo127Module,
  coreutils,
  dosfstools,
  e2fsprogs,
  exfatprogs,
  gnugrep,
  gptfdisk,
  grub2_efi,
  lib,
  makeWrapper,
  parted,
  systemd,
  util-linux,
  ...
}:

buildGo127Module (finalAttrs: {
  pname = "loopboot-usb";
  version = "0.1.0";

  __structuredAttrs = true;

  nativeBuildInputs = [
    makeWrapper
  ];

  wrapperPath = lib.makeBinPath [
    coreutils
    dosfstools
    e2fsprogs
    exfatprogs
    gptfdisk
    parted
    systemd
    util-linux
  ];

  vendorHash = null;
  src =
    with lib.fileset;
    toSource {
      root = ../../../../.;
      fileset = unions [
        ../../../../go.mod
        ../../../../internal/safeguard
        (difference ./. (maybeMissing ./README.md))
      ];
    };

  subPackages = [
    "pkgs/by-name/lo/loopboot-usb"
  ];

  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
    "-X main.version=${finalAttrs.version}"
    "-X main.defaultEFIPath=${placeholder "out"}/share/loopboot-usb/BOOTX64.EFI"
  ];

  # Build the standalone UEFI bootloader from nixpkgs grub2_efi at build time
  # so no prebuilt EFI binaries are committed to the repository.
  postInstall = ''
    mkdir --parents "$out/share/loopboot-usb"
    ${grub2_efi}/bin/grub-mkstandalone \
      --format=x86_64-efi \
      --output="$out/share/loopboot-usb/BOOTX64.EFI" \
      --locales="" \
      --themes="" \
      "boot/grub/grub.cfg=${./bootstrap-grub.cfg}"
  '';

  postFixup = ''
    wrapProgram "$out/bin/loopboot-usb" \
      --prefix PATH : "${finalAttrs.wrapperPath}"
  '';

  doCheck = true;

  doInstallCheck = true;
  nativeInstallCheckInputs = [
    gnugrep
  ];
  installCheckPhase = ''
    runHook preInstallCheck
    "$out/bin/loopboot-usb" help >/dev/null
    "$out/bin/loopboot-usb" render-grub-cfg | grep --quiet "search --no-floppy --label --set=iso_part LOOP_ISO"
    test -s "$out/share/loopboot-usb/BOOTX64.EFI"
    test "$(head --bytes=2 "$out/share/loopboot-usb/BOOTX64.EFI")" = "MZ"
    runHook postInstallCheck
  '';

  meta = {
    description = "Minimal UEFI loopback.cfg USB builder using nixpkgs grub2_efi";
    mainProgram = "loopboot-usb";
    platforms = [ "x86_64-linux" ];
  };
})

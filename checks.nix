{
  pkgs,
  nixpkgs,
  system,
  inputs,
  outputs,
  overlays,
}:

let
  inherit (pkgs) lib;
  upstreamPkgs = import nixpkgs { inherit system; };
  systemPackages = outputs.packages.${system};
  devShell = outputs.devShells.${system}.default;

  majorMinor =
    ver:
    let
      parts = lib.splitVersion ver;
    in
    "${builtins.elemAt parts 0}.${builtins.elemAt parts 1}";

  goModContent = builtins.readFile ./go.mod;
  goModMatch = builtins.match ".*\ngo ([0-9]+\\.[0-9]+(\\.[0-9]+)?).*" goModContent;
  goModMinor =
    if goModMatch == null then
      throw "checks.nix: could not find go directive in go.mod"
    else
      majorMinor (builtins.head goModMatch);

  findGoInput = lib.findFirst (x: (x.pname or null) == "go") null;

  devShellGo = findGoInput (devShell.buildInputs or [ ]);
  devShellGoMinor =
    if devShellGo == null then
      throw "checks.nix: go package not found in devShells.${system}.default"
    else
      majorMinor devShellGo.version;

  localGoPackages = lib.pipe systemPackages [
    (lib.mapAttrsToList (
      name: drv:
      let
        goInput = findGoInput (drv.nativeBuildInputs or [ ]);
        isLocalGo = goInput != null && (drv.vendorHash or "external") == null;
      in
      {
        inherit name isLocalGo goInput;
      }
    ))
    (builtins.filter (entry: entry.isLocalGo))
  ];

  goVersionErrors =
    (lib.optional (
      devShellGoMinor != goModMinor
    ) "devShells.${system}.default uses Go ${devShellGoMinor}, but go.mod uses Go ${goModMinor}")
    ++ (lib.optional (
      localGoPackages == [ ]
    ) "checks.nix: found no local Go packages to verify against Go ${goModMinor}")
    ++ (builtins.concatMap (
      entry:
      let
        pkgGoMinor = majorMinor entry.goInput.version;
      in
      lib.optional (
        pkgGoMinor != goModMinor
      ) "packages.${system}.${entry.name} uses Go ${pkgGoMinor}, but go.mod uses Go ${goModMinor}"
    ) localGoPackages);

  pkgsList = (lib.importJSON ./pkgs/list.json).packages;

  missingPackages = lib.filter (name: !(systemPackages ? ${name})) (builtins.attrNames pkgsList);

  overridePackageNames = lib.pipe ./overlays/overrides [
    builtins.readDir
    (lib.filterAttrs (
      name: type: type == "regular" && lib.hasSuffix ".nix" name && name != "default.nix"
    ))
    builtins.attrNames
    (map (lib.removeSuffix ".nix"))
  ];

  # home-manager is built and verified in the dedicated home-manager job via `nix run .#home-manager`.
  exemptPinnedPackages = [ "home-manager" ];

  requiredCachedPackages = lib.unique (
    overridePackageNames
    ++ lib.filter (name: !(builtins.elem name exemptPinnedPackages)) (builtins.attrNames pkgs.pinned)
  );

  missingCachedOverlayErrors = builtins.concatMap (
    name:
    let
      cfg = pkgsList.${name} or null;
    in
    (lib.optional (
      !(systemPackages ? ${name})
    ) "${name}: not exposed in outputs.packages.${system} (add to overlays/pinned.nix)")
    ++ (lib.optional (cfg == null || !(cfg.build or false))
      "${name}: must be listed in pkgs/list.json with \"build\": true so nix.yml packages job caches it"
    )
  ) requiredCachedPackages;

  isPackageFree =
    drv:
    let
      license = drv.meta.license or { };
    in
    lib.all (entry: entry.free or true) (lib.toList license);

  unfreeSyncErrors = lib.pipe pkgsList [
    (lib.mapAttrsToList (
      name: cfg:
      if !(systemPackages ? ${name}) then
        null
      else
        let
          declaredUnfree = cfg.unfree or false;
          actualUnfree = !(isPackageFree systemPackages.${name});
        in
        if declaredUnfree != actualUnfree then
          "${name}: pkgs/list.json unfree=${lib.boolToString declaredUnfree}, but meta.license unfree=${lib.boolToString actualUnfree}"
        else
          null
    ))
    (builtins.filter (err: err != null))
  ];

  staleWorkaroundRules = [
    {
      name = "crowdsec";
      upstream = upstreamPkgs.crowdsec.version;
      minVersion = "1.8.3";
      target = "overlays/overrides/crowdsec.nix";
    }
    {
      name = "ibus";
      upstream = upstreamPkgs.ibus.version;
      minVersion = "1.5.35";
      target = "overlays/overrides/ibus.nix and overlays/overrides/ibusMinimal.nix";
    }
    {
      name = "helix";
      upstream = upstreamPkgs.helix.version;
      minVersion = "26";
      target = "config/helix/languages.toml (language-server.rumdl)";
    }
    {
      name = "leaf-markdown-viewer";
      upstream = upstreamPkgs.leaf-markdown-viewer.version;
      minVersion = systemPackages.leaf-markdown-viewer.version;
      target = "pkgs/by-name/le/leaf-markdown-viewer";
    }
    {
      name = "openssh";
      upstream = upstreamPkgs.openssh.version;
      minVersion = "10.7";
      target = "overlays/pinned.nix (openssh_10_7 and opensshWithKerberos_10_7)";
    }
    {
      name = "tpm2-totp";
      upstream = upstreamPkgs.tpm2-totp.version;
      minVersion = "0.3.1";
      target = "overlays/overrides/tpm2-totp.nix and overlays/patches/tpm2-totp-reassert-plymouth-message.patch";
    }
  ];

  # NixOS/nixpkgs#496059 added lanzaboote-tool and lanzaboote-uefi-stub packages,
  # but the NixOS module (boot.lanzaboote) still lives in the external flake input.
  lanzabooteModuleInNixpkgs =
    builtins.pathExists (nixpkgs.outPath + "/nixos/modules/system/boot/loader/lanzaboote.nix")
    || builtins.pathExists (nixpkgs.outPath + "/nixos/modules/system/boot/lanzaboote.nix");

  contrastPatchedInNixpkgs =
    upstreamPkgs.contrast.version != "0.0.11"
    || lib.hasInfix "SetSelection" (upstreamPkgs.contrast.postPatch or "");

  staleWorkaroundErrors =
    (lib.pipe staleWorkaroundRules [
      (builtins.filter (rule: lib.versionAtLeast rule.upstream rule.minVersion))
      (map (
        rule:
        "Drop ${rule.target}: nixpkgs now provides ${rule.name} ${rule.upstream} (>= ${rule.minVersion})"
      ))
    ])
    ++ (lib.optional lanzabooteModuleInNixpkgs "Check flake.nix (inputs.lanzaboote): nixpkgs now provides a lanzaboote NixOS module")
    ++ (lib.optional contrastPatchedInNixpkgs "Drop overlays/overrides/contrast.nix: nixpkgs contrast no longer needs the rustc 1.100 ashpd workaround (NixOS/nixpkgs#607572)");

  installerConfig = outputs.nixosConfigurations.installer.config;
  installerFileName = installerConfig.image.fileName;
  installerLoopbackEntry = lib.findFirst (
    entry: entry.target == "/boot/grub/loopback.cfg"
  ) null installerConfig.isoImage.contents;

  installerIsoErrors =
    (lib.optional (
      !(lib.hasPrefix "nixos-live-" installerFileName)
    ) "installer image.fileName must start with \"nixos-live-\", got \"${installerFileName}\"")
    ++ (lib.optional (lib.hasInfix "minimal" installerFileName) "installer image.fileName must not contain \"minimal\", got \"${installerFileName}\"")
    ++ (lib.optional (installerConfig.isoImage.prependToMenuLabel != "Live ")
      "installer isoImage.prependToMenuLabel must be \"Live \", got \"${installerConfig.isoImage.prependToMenuLabel}\""
    )
    ++ (lib.optional (installerConfig.isoImage.appendToMenuLabel != " (Recovery & Installer)")
      "installer isoImage.appendToMenuLabel must be \" (Recovery & Installer)\", got \"${installerConfig.isoImage.appendToMenuLabel}\""
    )
    ++ (lib.optional (
      installerLoopbackEntry == null
    ) "installer isoImage.contents is missing /boot/grub/loopback.cfg")
    ++ (builtins.concatMap
      (
        mod:
        lib.optional (!(builtins.elem mod installerConfig.boot.initrd.kernelModules))
          "installer boot.initrd.kernelModules is missing \"${mod}\" required for loopboot-usb loopback boot"
      )
      [
        "loop"
        "exfat"
        "nls_utf8"
      ]
    );

  # Evaluate exported unfree NixOS modules together without building or caching any unfree packages.
  unfreeNixosModulesEval = nixpkgs.lib.nixosSystem {
    inherit system;
    specialArgs = { inherit inputs outputs overlays; };
    modules = [
      outputs.nixosModules.desktop
      outputs.nixosModules.desktop-unfree
      outputs.nixosModules.game
      outputs.nixosModules.game-unfree
      outputs.nixosModules.hardware
      outputs.nixosModules.cloudflare-warp
      outputs.nixosModules.swap
      outputs.nixosModules.vulkan-compute
      outputs.nixosModules.owner
      ./nixos/hosts/desktop-free/hardware-configuration.nix
      {
        networking.hostName = "unfree-modules-eval";
        system.stateVersion = "26.11";
        boot.loader.systemd-boot.enable = true;
        swapDevices = [
          {
            device = "/var/lib/swapfile";
            size = 16 * 1024;
          }
        ];
      }
    ];
  };
in
{
  pkgs-list-exists =
    lib.throwIf (missingPackages != [ ])
      "pkgs/list.json references unknown packages: ${lib.concatStringsSep ", " missingPackages}"
      (pkgs.runCommandLocal "check-pkgs-list-exists" { } "touch $out");

  overlay-packages-cached =
    lib.throwIf (missingCachedOverlayErrors != [ ])
      "Overlay/pinned packages missing from nix.yml packages cache:\n- ${lib.concatStringsSep "\n- " missingCachedOverlayErrors}"
      (pkgs.runCommandLocal "check-overlay-packages-cached" { } "touch $out");

  pkgs-list-unfree-sync =
    lib.throwIf (unfreeSyncErrors != [ ])
      "pkgs/list.json unfree mismatch:\n- ${lib.concatStringsSep "\n- " unfreeSyncErrors}"
      (pkgs.runCommandLocal "check-pkgs-list-unfree-sync" { } "touch $out");

  go-toolchain-sync =
    lib.throwIf (goVersionErrors != [ ])
      "Go toolchain version mismatch:\n- ${lib.concatStringsSep "\n- " goVersionErrors}"
      (pkgs.runCommandLocal "check-go-toolchain-sync" { } "touch $out");

  # Verify installer Live ISO filename, menu labels, initrd modules, and loopboot-usb
  # loopback.cfg syntax without building the full multi-gigabyte squashfs image.
  installer-iso-config =
    pkgs.runCommandLocal "check-installer-iso-config"
      {
        nativeBuildInputs = [
          pkgs.gnugrep
          pkgs.grub2_efi
        ];
      }
      (
        if installerIsoErrors != [ ] then
          ''
            cat >&2 <<'EOF'
            Installer ISO configuration check failed:
            ${lib.concatMapStringsSep "\n" (err: "- ${err}") installerIsoErrors}
            EOF
            exit 1
          ''
        else
          ''
            set -euo pipefail
            grub-script-check ${installerLoopbackEntry.source}
            grep -Fq 'source /EFI/BOOT/grub.cfg' ${installerLoopbackEntry.source}
            grep -Fq '$lockdown' ${installerLoopbackEntry.source}
            grep -Fq 'fwsetup' ${installerLoopbackEntry.source}
            touch "$out"
          ''
      );

  # Fail at build time instead of using `assert` in overlays so `nix flake show`,
  # `nix-diff-closures`, and unrelated builds still finish when upstream catches up.
  stale-workarounds = pkgs.runCommandLocal "check-stale-workarounds" { } (
    if staleWorkaroundErrors == [ ] then
      "touch $out"
    else
      ''
        cat >&2 <<'EOF'
        Stale upstream workarounds can be dropped:
        ${lib.concatMapStringsSep "\n" (err: "- ${err}") staleWorkaroundErrors}
        EOF
        exit 1
      ''
  );

  # Verify exported unfree NixOS modules evaluate cleanly (including assertions and
  # allowUnfreePredicate) while discarding string context so no unfree outputs build.
  unfree-nixos-modules-eval =
    builtins.seq
      (builtins.unsafeDiscardStringContext unfreeNixosModulesEval.config.system.build.toplevel.drvPath)
      (pkgs.runCommandLocal "check-unfree-nixos-modules-eval" { } "touch $out");
}

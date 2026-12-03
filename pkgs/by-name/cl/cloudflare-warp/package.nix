{
  lib,
  pkgs,
  fetchurl,
  buildGo127Module,
  libpcap,
  testers,
}:

# Why overrideAttrs on top of pkgs.cloudflare-warp instead of a full fork?
# 1. WARP depends heavily on upstream cloud services. Outdated clients may be blocked
#    quickly when upstream changes or incidents happen (for example, CA trust issues).
#    This repository needs to update it fast without waiting for nixpkgs channels.
# 2. While nixos/modules/cloudflare-warp.nix enables the module,
#    independent package updates can still cause small differences.
# 3. Reusing packaging logic (patchelf, desktop items, runtime dependencies) from
#    pkgs.cloudflare-warp minimizes drift from what the NixOS module expects.
#
# Why decouple macOS (Darwin)?
# - Upstream nixpkgs updates often slow down because of macOS packaging and hash sync.
# - This repository does not use Cloudflare WARP on Darwin.
# - Cloudflare does not clearly promise the same version releases across Linux and macOS.
# Therefore, macOS sources are intentionally dropped and only Linux hashes are kept here.
#
# Why only support x86_64-linux?
# - This repository currently only needs Cloudflare WARP on x86_64-linux.
# - Supporting only this platform avoids multi-platform hash sync and keeps the updater script minimal.
#
# Why stay on Noble (Ubuntu 24.04)?
# - Cloudflare provides deb packages for multiple distros, but upstream nixpkgs uses Noble.
# - The autoPatchelfHook and buildInputs in nixpkgs are tested for Noble binaries.
#   Changing distro names brings risk of ABI and shared library mismatches during patching.
let
  version = "2026.9.3927.0";

  # Pin expected Debian metadata and installed integration files so upstream packaging
  # changes fail fast instead of silently breaking the NixOS module on auto-updates.
  expectedDepends = lib.concatStringsSep "\n" [
    "ca-certificates"
    "desktop-file-utils"
    "gnupg2"
    "iproute2"
    "libayatana-appindicator3-1"
    "libc6"
    "libcap2-bin"
    "libdbus-1-3"
    "libnss3-tools"
    "libpcap0.8"
    "libtss2-esys-3.0.2-0t64"
    "libtss2-tctildr0t64"
    "libwebkit2gtk-4.1-0"
    "nftables"
  ];

  expectedIntegrationFiles = lib.concatStringsSep "\n" [
    "lib/systemd/system/warp-svc.service"
    "lib/systemd/user/warp-taskbar.service"
    "share/applications/com.cloudflare.WarpTaskbar.desktop"
    "share/applications/com.cloudflare.warp.desktop"
    "share/dbus-1/services/com.cloudflare.WarpTaskbar.service"
  ];
in
pkgs.cloudflare-warp.overrideAttrs (
  finalAttrs: previousAttrs: {
    inherit version;

    src = fetchurl {
      name = "cloudflare-warp_${version}_amd64.deb";
      url = "https://downloads.cloudflareclient.com/v1/download/noble-intel/version/${version}";
      hash = "sha256-G9Hb0wtbWboX3VEjQO5KJJ1Oo3BJHvsbIl2rQ7Ew/2M=";
    };

    # Upstream nixpkgs patches warp-dex against `${libpcap}/lib/libpcap.so`,
    # but libpcap is multi-output and keeps the shared library in its `lib` output.
    postInstall = (previousAttrs.postInstall or "") + ''
      patchelf --replace-needed ${libpcap}/lib/libpcap.so ${lib.getLib libpcap}/lib/libpcap.so "$out/bin/warp-dex"
    '';

    postInstallCheck = (previousAttrs.postInstallCheck or "") + ''
      "$out/bin/warp-diag" --version
      "$out/bin/warp-dex" --version

      actual_depends="$(dpkg-deb --field "$src" Depends | tr ',' '\n' | sed 's/^ *//; s/ *$//' | sed '/^$/d' | sort)"
      diff --unified <(printf '%s\n' ${lib.escapeShellArg expectedDepends}) <(printf '%s\n' "$actual_depends")

      actual_files="$(cd "$out" && find -L lib/systemd share/applications share/dbus-1/services -type f | sort)"
      diff --unified <(printf '%s\n' ${lib.escapeShellArg expectedIntegrationFiles}) <(printf '%s\n' "$actual_files")

      for unit in \
        "$out/lib/systemd/system/warp-svc.service" \
        "$out/lib/systemd/user/warp-taskbar.service" \
        "$out/share/applications/com.cloudflare.WarpTaskbar.desktop" \
        "$out/share/applications/com.cloudflare.warp.desktop"
      do
        while IFS= read -r line; do
          case "$line" in
            ExecStart="$out"/*|Exec="$out"/*) ;;
            *)
              echo "Unexpected unpatched Exec path in $unit: $line" >&2
              exit 1
              ;;
          esac
        done < <(grep -E '^(ExecStart|Exec)=' "$unit")
      done
    '';

    passthru = (previousAttrs.passthru or { }) // {
      updateScript = lib.getExe (buildGo127Module {
        pname = "update-cloudflare-warp";
        version = "0.0.1";

        __structuredAttrs = true;

        vendorHash = null;
        src =
          with lib.fileset;
          toSource {
            root = ../../../../.;
            fileset = unions [
              ../../../../go.mod
              ../../../../cmd/pkg-update
            ];
          };

        subPackages = [
          "cmd/pkg-update"
        ];

        env.CGO_ENABLED = 0;

        ldflags = [
          "-s"
          "-w"
          "-X main.defaultTarget=cloudflare-warp"
          "-X main.ietsBin=${lib.getExe pkgs.pinned.iets}"
        ];

        meta.mainProgram = "pkg-update";
      });

      tests = (previousAttrs.passthru.tests or { }) // {
        nixos = testers.runNixOSTest {
          name = "cloudflare-warp";

          nodes.machine =
            { lib, ... }:
            {
              imports = [
                ../../../../nixos/modules/cloudflare-warp.nix
              ];

              # runNixOSTest sets nixpkgs to read-only, so declare the custom option
              # used by cloudflare-warp.nix without re-instantiating nixpkgs.
              options.nixpkgs.allowedUnfreePackageNames = lib.mkOption {
                type = lib.types.listOf lib.types.str;
                default = [ ];
              };

              config.services.cloudflare-warp.package = lib.mkForce finalAttrs.finalPackage;
            };

          testScript = ''
            machine.wait_for_unit("cloudflare-warp.service")
            pid_before = machine.succeed("systemctl show --property=MainPID --value cloudflare-warp.service").strip()
            assert pid_before != "0", "cloudflare-warp.service has no MainPID"

            machine.sleep(2)
            state = machine.succeed("systemctl show --property=ActiveState,MainPID --value cloudflare-warp.service").splitlines()
            assert state == ["active", pid_before], f"cloudflare-warp.service restarted or stopped: {state}"

            machine.succeed("warp-cli --accept-tos status")

            for cmd in [
                "warp-cli --accept-tos mode tunnel_only",
                "warp-cli --accept-tos tunnel host add tailscale.com",
            ]:
                rc, out = machine.execute(f"{cmd} 2>&1")
                assert rc == 0 or "Missing registration" in out, f"Unexpected result for `{cmd}` (rc={rc}): {out}"

            machine.succeed("warp-cli --accept-tos settings")

            machine.succeed("systemd-analyze verify /etc/systemd/system/cloudflare-warp.service")
            machine.succeed("XDG_RUNTIME_DIR=/tmp systemd-analyze --user verify /etc/systemd/user/warp-taskbar.service")
          '';
        };
      };
    };

    meta = previousAttrs.meta // {
      platforms = [
        "x86_64-linux"
      ];
    };
  }
)

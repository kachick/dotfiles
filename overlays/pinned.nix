{
  ghadiag,
  home-manager,
}:
final: _prev:
let
  system = final.stdenvNoCC.hostPlatform.system;

  # Track OpenSSH 10.7 ahead of nixpkgs-unstable without overriding pkgs.openssh
  # globally (which would rebuild git and other downstream packages). Falls back
  # to upstream once nixpkgs catches up so Hydra binary cache is reused.
  mkOpenssh107 =
    basePkg:
    let
      version = "10.7p2";
    in
    if final.lib.versionOlder basePkg.version version then
      basePkg.overrideAttrs (
        finalAttrs: prevAttrs: {
          inherit version;
          src = final.fetchurl {
            url = "mirror://openbsd/OpenSSH/portable/openssh-${finalAttrs.version}.tar.gz";
            hash = "sha256-FvkQB64LlzC6+qLV8uzwheA+gV0sQoPDJbS/uyDRJGA=";
          };
          patches = builtins.filter (
            p: !(builtins.isAttrs p && p ? name && p.name == "openssh-auth-passwd-include-stdlib.patch")
          ) (prevAttrs.patches or [ ]);
          configureFlags = map (f: if f == "--with-ldns" then "--with-experimental-ldns" else f) (
            prevAttrs.configureFlags or [ ]
          );
        }
      )
    else
      basePkg;
in
{
  # Pinned or external packages that we want to build and cache in CI.
  #
  # Limitation: Don't add unfree packages such as cloudflare-warp, vscode
  pinned = {
    ghadiag = ghadiag.packages.${system}.default;

    inherit (_prev)
      # See GH-1085, GH-1134, and GH-1402
      # The zed-editor package has been very flaky in Hydra: https://discourse.nixos.org/t/why-is-zed-editor-not-cached/60452/4
      # Build and cache it in CI to ensure fast availability.
      zed-editor
      # Exposed as .#nix-update for update-local-packages.yml
      nix-update
      ;

    # Expose overridden packages for dedicated CI builds and binary caching
    inherit (final)
      contrast
      cosmic-comp
      cosmic-greeter
      ibus
      ibusMinimal
      passage
      ;
    # tpm2-totp is enabled with Plymouth in nixos/modules/tpm2-totp.nix
    tpm2-totp = final.tpm2-totp.override { withPlymouth = true; };

    # Track the latest Go 1.27 security patch ahead of nixpkgs staging-next
    # without overriding pkgs.go_1_27 globally (which would rebuild all upstream
    # Go packages). Falls back to _prev.go_1_27 automatically once nixpkgs
    # catches up so Hydra binary cache is reused without removing this pin.
    go_1_27 =
      let
        version = "1.27.5";
      in
      if final.lib.versionOlder _prev.go_1_27.version version then
        _prev.go_1_27.overrideAttrs (
          finalAttrs: _prevAttrs: {
            inherit version;
            src = final.fetchurl {
              url = "https://go.dev/dl/go${finalAttrs.version}.src.tar.gz";
              hash = "sha256-cri6xmlmaxpycG8HA7q/iTbzFhg6/UzcR5rbKlmzR3k=";
            };
          }
        )
      else
        _prev.go_1_27;

    openssh_10_7 = mkOpenssh107 _prev.openssh;
    opensshWithKerberos_10_7 = mkOpenssh107 _prev.opensshWithKerberos;

    # Pinning home-manager from the flake input
    home-manager = home-manager.packages.${system}.home-manager;
  };
}

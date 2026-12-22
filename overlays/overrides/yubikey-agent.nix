{
  lib,
  prev,
  fetchFromGitHub,
  libnotify,
  stdenv,
}:

let
  version = "0.2.0";
in
# Bump yubikey-agent to v0.2.0 for post-quantum hybrid SSH keys (ssh-mldsa44-ed25519 /
# ssh-mldsa87-p384) and multi-YubiKey shared PC/SC support until nixos-unstable carries
# NixOS/nixpkgs#605248.
if lib.versionOlder prev.yubikey-agent.version version then
  prev.yubikey-agent.overrideAttrs (
    _finalAttrs: _prevAttrs: {
      inherit version;
      src = fetchFromGitHub {
        owner = "FiloSottile";
        repo = "yubikey-agent";
        rev = "v${version}";
        hash = "sha256-YIIw2pqEoG1jZs9uQfhaXM5Tfj6aXTIrpQ4UrAbY/nY=";
      };
      vendorHash = "sha256-yPzy0r5ogxSE6A433OalqcGVuEvtLm+Vn2fRSXfWdk4=";
      postPatch = lib.optionalString stdenv.hostPlatform.isLinux ''
        substituteInPlace main.go --replace-fail 'notify-send' ${libnotify}/bin/notify-send
      '';
      # v0.2.0 ships an APDU fake-YubiKey test suite and dropped main.Version / subPackages workaround.
      doCheck = true;
      subPackages = null;
      ldflags = [ "-s" ];
      postInstall = lib.optionalString stdenv.hostPlatform.isLinux ''
        mkdir -p $out/lib/systemd/user
        substitute contrib/systemd/user/yubikey-agent.service $out/lib/systemd/user/yubikey-agent.service \
          --replace-fail 'ExecStart=yubikey-agent' "ExecStart=$out/bin/yubikey-agent"
      '';
    }
  )
else
  prev.yubikey-agent

{
  lib,
  config,
  pkgs,
  ...
}:

let
  # SSH files cannot use XDG Base Directory.
  # I don't have permission to read https://bugzilla.mindrot.org/show_bug.cgi?id=2050, but several sources tells us, it is the answer
  #   - https://wiki.archlinux.jp/index.php/XDG_Base_Directory
  #   - https://superuser.com/a/1606519/120469
  sshDir = "${config.home.homeDirectory}/.ssh";
  localKnownHostsPath = "${sshDir}/known_hosts.local";
  sshPackage =
    if config.programs.ssh.package != null then config.programs.ssh.package else pkgs.openssh;

  # Verify at build/apply time that the rendered client ssh_config (excluding local
  # Includes) resolves to a non-empty list containing only ML-KEM key exchange algorithms.
  sshPqcKexCheck =
    pkgs.runCommandLocal "check-ssh-client-pqc-kex"
      {
        nativeBuildInputs = [
          sshPackage
          pkgs.gnugrep
          pkgs.gnused
        ];
      }
      ''
        set -euo pipefail
        grep -v '^Include ' ${config.home.file.".ssh/config".source} > ./ssh_config
        chmod 0600 ./ssh_config
        kex=$(HOME=/homeless-shelter ssh -F ./ssh_config -G example.invalid | sed -n 's/^kexalgorithms //Ip')
        if [ -z "$kex" ]; then
          printf 'check-ssh-client-pqc-kex: resolved KexAlgorithms is empty\n' >&2
          exit 1
        fi
        IFS=, read -ra algos <<< "$kex"
        for algo in "''${algos[@]}"; do
          if ! printf '%s\n' "$algo" | grep -Eq '^mlkem[0-9]+'; then
            printf 'check-ssh-client-pqc-kex: unexpected non-ML-KEM KEX "%s" (resolved: %s)\n' "$algo" "$kex" >&2
            exit 1
          fi
        done
        touch "$out"
      '';
in
# - id_*: Do NOT share in different machines, do NOT tell to anyone. They are secrets.
# - id_*.pub: I CAN register them for different services.
{
  # https://github.com/nix-community/home-manager/blob/release-26.11/modules/services/ssh-agent.nix
  services.ssh-agent = {
    enable = true;
    defaultMaximumIdentityLifetime = 60 * 60 * 24 * 7;
    # Allow loading YubiKey PIV keys via libykcs11.so without opening arbitrary PKCS#11 paths.
    pkcs11Whitelist = [ "${pkgs.yubico-piv-tool}/lib/libykcs11.so*" ];
  };

  # Stable PKCS#11 library path across yubico-piv-tool store path updates.
  # OpenSSH ssh-agent resolves symlinks with realpath(3) before checking pkcs11Whitelist.
  # Inspect PIV public keys with: `ssh-keygen -D ~/.local/share/pkcs11/libykcs11.so`
  xdg.dataFile."pkcs11/libykcs11.so".source = "${pkgs.yubico-piv-tool}/lib/libykcs11.so";

  # Reload YubiKey PIV keys into ssh-agent after boot, sleep/resume, or replug.
  # Force SSH_ASKPASS_REQUIRE=never so an askpass helper for SSH login keys never
  # sends the wrong passphrase to PIV (3 wrong tries lock the PIV PIN).
  home.packages = [
    (pkgs.writeShellApplication {
      name = "ssh-add-yubikey";
      runtimeInputs = [ config.services.ssh-agent.package ];
      text = ''
        lib="${config.xdg.dataHome}/pkcs11/libykcs11.so"
        ssh-add -e "$lib" 2>/dev/null || true
        printf 'Enter the YubiKey PIV PIN (6-8 chars) at the prompt below.\n' >&2
        SSH_ASKPASS_REQUIRE=never exec ssh-add -s "$lib"
      '';
    })
  ];

  home.file = {
    "${sshDir}/control/.keep".text = "Make ControlPath shorter";
  };

  home.activation = {
    ensureWritableKnownHosts = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
      run touch '${localKnownHostsPath}'
    '';
    # Pull the build-time PQC KEX check into activationPackage so apply fails before
    # activation if OpenSSH defaults ever introduce a non-ML-KEM algorithm.
    verifySshPqcKex = lib.hm.dag.entryBefore [ "writeBoundary" ] ''
      : "${sshPqcKexCheck}"
    '';
  };
  # https://github.com/nix-community/home-manager/blob/release-26.11/modules/programs/ssh.nix
  programs.ssh = {
    enable = true;

    # See https://github.com/nix-community/home-manager/pull/7655 for background
    enableDefaultConfig = false;

    # Enable custom or temporary config without `home-manager switch`
    includes = [ "${sshDir}/config.local" ];

    # https://www.clear-code.com/blog/2023/4/3/recommended-ssh-config.html
    # https://gitlab.com/clear-code/ssh.d/-/blob/main/global.conf?ref_type=heads
    extraConfig = ''
      PasswordAuthentication no

      # default: "ask"
      # Candidates: "accept-new". Don't use "no" as possible
      StrictHostKeyChecking yes

      # Update ~/.ssh/known_hosts.local (remove old key, check fingerprint, append):
      #   ssh-keygen -f ~/.ssh/known_hosts.local -R <host>
      #   ssh-keyscan -4 -t mldsa44-ed25519 <host> | tee /tmp/host.pub | ssh-keygen -lf -
      #   cat /tmp/host.pub >> ~/.ssh/known_hosts.local && rm --force /tmp/host.pub
    '';

    # You should consider the order of entries. ssh_config(client) prefers `first wins last`. It means fallbacking `*` should be last.
    # Realizing the ordering can not be done in Nix's attribute set. `DAG` by home-manager will be required for this purpose.
    #   - https://github.com/nix-community/home-manager/blob/295d90e22d557ccc3049dc92460b82f372cd3892/modules/programs/ssh.nix#L100-L102
    #   - https://github.com/nix-community/home-manager/blob/295d90e22d557ccc3049dc92460b82f372cd3892/modules/programs/ssh.nix#L531-L547
    settings =
      let
        hosts = {
          # For local VM/container SSH port forwards such as WSL2 and podman-machine.
          # Keep forwardAgent disabled.
          "localhost" = {
            StrictHostKeyChecking = "ask";
            UserKnownHostsFile = "/dev/null";
          };
        };

        domains = {
          # mDNS via avahi. Do not enable forwardAgent or accept-new for unauthenticated
          # wildcard "*.local" hosts; configure trusted hosts per host in ~/.ssh/config.local.
          "*.local" = lib.hm.dag.entryAfter (builtins.attrNames hosts) {
            # Avoid connection hangs caused by missing IPv6 scope ID on link-local (fe80::)
            # and unstable dual-stack SLAAC privacy addresses on local mDNS hosts
            addressFamily = "inet";
          };

          # Do not enable forwardAgent for wildcard "*.ts.net" here.
          # Tailscale networks can include shared or lower-trust hosts where root could
          # use a forwarded local SSH agent socket. Enable ForwardAgent per host in
          # ~/.ssh/config.local when needed.
        };

        fallbacks = {
          "*" = lib.hm.dag.entryAfter (builtins.attrNames domains) {
            # https://groups.google.com/g/opensshunixdev/c/e5-kTKpxcaI/m/bdVNyL4BBAAJ
            hashKnownHosts = false;

            # Keep known_hosts writable for local hosts while StrictHostKeyChecking=yes stays fail-closed.
            userKnownHostsFile = localKnownHostsPath;

            # unit: seconds
            serverAliveInterval = 60;

            forwardAgent = false;

            controlMaster = "auto";
            controlPersist = "10m";
            # Using %r by default often causes `ControlPath too long` errors, especially when using upterm.
            # See following resources and GH-1030
            # https://github.com/nix-community/home-manager/blob/20665c6efa83d71020c8730f26706258ba5c6b2a/modules/programs/ssh.nix#L424-L430
            # https://github.com/owenthereal/upterm/issues/283#issuecomment-2508582116
            # And just avoiding %r is not enough for `tailscale ssh`. So, only use %C to avoid it.
            # https://gist.github.com/andyvanee/bcf95b1044b80e72b4a42933549a079b
            controlPath = "~/.ssh/control/%C";

            addKeysToAgent = "yes";

            # https://serverfault.com/a/1109184/112217
            checkHostIP = false;

            # Remove classical and non-ML-KEM KEX from OpenSSH defaults instead of pinning
            # a single algorithm name, so future ML-KEM upgrades apply automatically while
            # `verifySshPqcKex` fails closed if a non-ML-KEM default ever appears.
            # Override per host in ~/.ssh/config.local for legacy devices.
            KexAlgorithms = "-curve25519-*,ecdh-sha2-*,diffie-hellman-*,sntrup*";

            # OpenSSH 10.6 lists ssh-mldsa44-ed25519 last by default; prepend it so
            # post-quantum hybrid auth is chosen whenever the server supports it.
            HostKeyAlgorithms = "^ssh-mldsa44-ed25519-cert,ssh-mldsa44-ed25519";
            PubkeyAcceptedAlgorithms = "^ssh-mldsa44-ed25519-cert,ssh-mldsa44-ed25519";

            # Offer only the login key over SSH so signing keys in ssh-agent are never exposed to remote hosts.
            IdentityFile = "~/.ssh/id_mldsa44_ed25519";
            IdentitiesOnly = true;
          };
        };
      in
      hosts // domains // fallbacks;
  };
}

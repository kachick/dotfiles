{
  config,
  pkgs,
  ...
}:

let
  passage_identity_dir = "${config.xdg.configHome}/passage";
  bw_missing_runtime_dir_guard = pkgs.writeText "bitwarden-cli-requires-xdg-runtime-dir" ''
    XDG_RUNTIME_DIR is not set.
    BITWARDENCLI_APPDATA_DIR points here so Bitwarden CLI does not write vault data to disk.

    Pass a temporary directory when running bw in this environment:
      BITWARDENCLI_APPDATA_DIR="$(mktemp -d)" bw ...
  '';
in
{
  home.sessionVariables = rec {
    # Do NOT include the identity here
    PASSAGE_DIR = "${config.xdg.dataHome}/passage/store";

    # Hardware plugin stubs (`AGE-PLUGIN-FIDO2-HMAC-...`), not raw secret keys.
    # Generate with `age-plugin-fido2-hmac --generate` (separate identity = yes) and keep chmod 600.
    # Put the stub for the plugged-in token first; `age` starts a new plugin process for each line,
    # so a non-matching first line asks for the PIN again.
    PASSAGE_IDENTITIES_FILE = "${passage_identity_dir}/fido2-hmac-stubs";

    # List native age1pq1... recipients (re-encrypt with `passage reencrypt`, verify with `age-inspect`).
    PASSAGE_RECIPIENTS_FILE = "${PASSAGE_DIR}/.age-recipients";

    # Reject legacy non-PQC keys for both encryption and decryption (use ALLOW_ONLY_DECRYPT during migrations).
    # https://age-encryption.org/pq-warning
    AGE_PQC_REQUIRED = "YES";
    AGE_PQC_WARNINGS = "VERBOSE";

    # Prevent saving encrypted vault and local state to disk on poweroff or logout.
    # Bitwarden CLI stores both config and encrypted vault cache together in data.json.
    # Fall back to a read-only file when XDG_RUNTIME_DIR is unset so bw fails instead of writing to disk or /bitwarden.
    BITWARDENCLI_APPDATA_DIR = "\${XDG_RUNTIME_DIR:-${bw_missing_runtime_dir_guard}}/bitwarden";
  };

  home.file."${passage_identity_dir}/.keep".text =
    "Keep this directory because of passage and age does not create the file if directory is missing";

  home.packages = with pkgs; [
    age # Candidates: rage
    age-plugin-fido2-hmac
    age-plugin-fido2prf

    # Age fork of `pass`, also supports rage with $PASSAGE_AGE.
    passage

    yubikey-manager # `ykman`
    yubico-piv-tool # Provides libykcs11.so for optional on-demand PIV PKCS#11 signing
    local.unlock-ssh-keys # Load passage-backed SSH login and Git signing keys into ssh-agent

    # Returns `nocbor` for FIDO1 devices, such as the older Feitian OEM Google Titan.
    libfido2 # `fido2-token -L`, `fido2-token -I /dev/hidrawN`.
  ];
}

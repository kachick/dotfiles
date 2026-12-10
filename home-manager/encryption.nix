{
  config,
  pkgs,
  ...
}:

# See https://github.com/kachick/dotfiles/wiki/Encryption for the extracted comments

let
  passage_identity_dir = "${config.xdg.configHome}/passage";
in
{
  home.sessionVariables = rec {
    # Do NOT include the identity here
    PASSAGE_DIR = "${config.xdg.dataHome}/passage/store";

    # Create with: `age-keygen -pq | age --passphrase --armor`
    PASSAGE_IDENTITIES_FILE = "${passage_identity_dir}/identities.age";

    # Create with: `age --decrypt "$PASSAGE_IDENTITIES_FILE" | age-keygen -y`
    PASSAGE_RECIPIENTS_FILE = "${PASSAGE_DIR}/.age-recipients";

    # Reject legacy non-PQC keys for both encryption and decryption.
    # https://age-encryption.org/pq-warning
    AGE_PQC_REQUIRED = "YES";
    AGE_PQC_WARNINGS = "VERBOSE";

    # Prevent saving encrypted vault and local state to disk on poweroff or logout.
    # Bitwarden CLI stores both config and encrypted vault cache together in data.json.
    BITWARDENCLI_APPDATA_DIR = "$XDG_RUNTIME_DIR/bitwarden";
  };

  home.file."${passage_identity_dir}/.keep".text =
    "Keep this directory because of passage and age does not create the file if directory is missing";

  home.packages = with pkgs; [
    age # Candidates: rage

    # Temporary candidates for FIDO2 hardware key evaluation; keep one after testing.
    age-plugin-fido2-hmac
    age-plugin-fido2prf

    # Age fork of `pass`, also supports rage with $PASSAGE_AGE.
    passage

    yubikey-manager # `ykman`
    yubico-piv-tool # Provides libykcs11.so for PIV PKCS#11
  ];
}

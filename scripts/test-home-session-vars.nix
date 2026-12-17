let
  getFlake = builtins.getAttr "getFlake" builtins;
  flake = getFlake (toString ../.);
  pkgs = flake.inputs.nixpkgs.legacyPackages.x86_64-linux;
  sessionVars = flake.homeConfigurations."visitor@container".config.home.sessionVariablesPackage;
in
pkgs.runCommand "test-home-session-vars" { } ''
  export HOME=/home/visitor USER=visitor
  unset XDG_RUNTIME_DIR
  . ${sessionVars}/etc/profile.d/hm-session-vars.sh
  if [[ ":$PATH:" != *":$HOME/.nix-profile/bin:"* ]]; then
    echo "ERROR: PATH does not contain \$HOME/.nix-profile/bin" >&2
    exit 1
  fi
  if [[ "$BITWARDENCLI_APPDATA_DIR" == "/bitwarden" || "$BITWARDENCLI_APPDATA_DIR" != */bitwarden ]]; then
    echo "ERROR: unexpected BITWARDENCLI_APPDATA_DIR when XDG_RUNTIME_DIR is unset: $BITWARDENCLI_APPDATA_DIR" >&2
    exit 1
  fi
  bw_guard="''${BITWARDENCLI_APPDATA_DIR%/bitwarden}"
  if [[ ! -f "$bw_guard" ]]; then
    echo "ERROR: expected fail-closed guard file at $bw_guard" >&2
    exit 1
  fi
  if mkdir --parents "$BITWARDENCLI_APPDATA_DIR" 2>/dev/null; then
    echo "ERROR: BITWARDENCLI_APPDATA_DIR must not be writable when XDG_RUNTIME_DIR is unset" >&2
    exit 1
  fi

  (
    unset __HM_SESS_VARS_SOURCED
    export XDG_RUNTIME_DIR=/run/user/1000
    . ${sessionVars}/etc/profile.d/hm-session-vars.sh
    if [[ "$BITWARDENCLI_APPDATA_DIR" != "/run/user/1000/bitwarden" ]]; then
      echo "ERROR: unexpected BITWARDENCLI_APPDATA_DIR when XDG_RUNTIME_DIR is set: $BITWARDENCLI_APPDATA_DIR" >&2
      exit 1
    fi
  )
  touch $out
''

{
  lib,
  stdenvNoCC,
  cacert,
  dprint,
  jq,
  runCommand,
}:

let
  configFile = ../../../../config/dprint/dprint.jsonc;
in
# Fixed-output derivation that caches the global dprint npm plugins into the Nix store
# so offline boots (such as the recovery Live ISO) can format without network access
# while keeping config/dprint/dprint.jsonc unchanged and free of Nix store paths.
#
# Why only npm plugins?
# Legacy URL plugins compile directly into CPU-specific .cwasm files without keeping raw
# .wasm files under cache/npm, so the FOD hash would vary across hosts and miss the cache
# on different CPUs. Reject non-npm plugins fail-closed.
stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "dprint-global-plugin-cache";
  version = "0.1.0";

  dontUnpack = true;
  dontConfigure = true;
  dontInstall = true;

  nativeBuildInputs = [
    cacert
    dprint
    jq
  ];

  SSL_CERT_FILE = "${cacert}/etc/ssl/certs/ca-bundle.crt";

  outputHashAlgo = "sha256";
  outputHashMode = "recursive";
  outputHash = "sha256-cJO/0gJS2t5n1XOMf71tshfWaBOUikLqyj9L3IY2LBI=";

  # Run dprint install to fill cache/npm, verify every resolved plugin uses the npm:
  # scheme, and keep only the portable npm/ cache plus a sorted manifest of package dirs.
  # Drop plugins/*.cwasm because Wasmtime AOT files include CPU feature signatures.
  buildPhase = ''
    runHook preBuild

    cache_dir="$TMPDIR/dprint-cache"
    mkdir --parents "$cache_dir"
    DPRINT_CACHE_DIR="$cache_dir" dprint install --config "${configFile}"

    plugin_meta_files=("$cache_dir"/plugins/*.json)
    if [ ! -e "''${plugin_meta_files[0]}" ]; then
      echo "No resolved plugin metadata found in $cache_dir/plugins" >&2
      exit 1
    fi

    non_npm="$(jq --raw-output 'select((.source | startswith("npm:")) | not) | .source' "''${plugin_meta_files[@]}")"
    if [ -n "$non_npm" ]; then
      echo "Non-npm plugins cannot be cached with a stable hash in dprint-global-plugin-cache:" >&2
      echo "$non_npm" >&2
      exit 1
    fi

    if [ ! -d "$cache_dir/npm" ]; then
      echo "Expected $cache_dir/npm directory was not created by dprint install" >&2
      exit 1
    fi

    mkdir --parents "$out"
    cp --recursive "$cache_dir/npm" "$out/npm"

    find "$out/npm" -type f -name '.dprint-npm-meta.json' -printf '%h\n' \
      | sed "s|^$out/||" \
      | LC_ALL=C sort \
      > "$out/manifest.txt"

    if [ ! -s "$out/manifest.txt" ]; then
      echo "No cached npm plugin directories found under $out/npm" >&2
      exit 1
    fi

    find "$out" -type d -exec chmod 0755 {} +
    find "$out" -type f -exec chmod 0644 {} +

    runHook postBuild
  '';

  passthru.tests.offline-format =
    runCommand "dprint-global-plugin-cache-offline-test"
      {
        nativeBuildInputs = [ dprint ];
      }
      ''
        cache_dir="$TMPDIR/dprint-cache"
        mkdir --parents "$cache_dir"
        while IFS= read -r rel; do
          dest="$cache_dir/$rel"
          mkdir --parents "$(dirname "$dest")"
          cp --recursive --no-preserve=mode "${finalAttrs.finalPackage}/$rel" "$dest"
        done < "${finalAttrs.finalPackage}/manifest.txt"

        export DPRINT_CACHE_DIR="$cache_dir"
        json_out="$(printf '{"a":1}\n' | dprint fmt --config "${configFile}" --stdin test.json)"
        test "$json_out" = '{ "a": 1 }'

        nix_out="$(printf '{a=1;}\n' | dprint fmt --config "${configFile}" --stdin test.nix)"
        test "$nix_out" = '{ a = 1; }'

        yaml_out="$(printf 'a:  1\n' | dprint fmt --config "${configFile}" --stdin test.yaml)"
        test "$yaml_out" = 'a: 1'

        touch "$out"
      '';

  meta = {
    description = "Pre-fetched npm plugin cache for global dprint offline formatting";
    license = lib.licenses.mit;
  };
})

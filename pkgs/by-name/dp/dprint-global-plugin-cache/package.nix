{
  lib,
  stdenvNoCC,
  fetchurl,
  gnutar,
  gzip,
  dprint,
  runCommand,
}:

let
  configFile = ../../../../config/dprint/dprint.jsonc;
  hashes = lib.importJSON ./hashes.json;

  parseNpmSpec =
    spec:
    let
      withoutPrefix =
        if lib.hasPrefix "npm:" spec then
          lib.removePrefix "npm:" spec
        else
          throw "dprint-global-plugin-cache: unsupported non-npm plugin specifier '${spec}'";
      parts = lib.splitString "@" withoutPrefix;
      isScoped = lib.hasPrefix "@" withoutPrefix;
      pkgName =
        if isScoped then
          if builtins.length parts == 3 then
            "@${builtins.elemAt parts 1}"
          else
            throw "dprint-global-plugin-cache: expected version-pinned scoped npm specifier, got '${spec}'"
        else if builtins.length parts == 2 then
          builtins.elemAt parts 0
        else
          throw "dprint-global-plugin-cache: expected version-pinned npm specifier, got '${spec}'";
      version = lib.last parts;
      unscopedName = lib.last (lib.splitString "/" pkgName);
    in
    {
      inherit pkgName version;
      pkgVer = "${pkgName}@${version}";
      url = "https://registry.npmjs.org/${pkgName}/-/${unscopedName}-${version}.tgz";
    };

  plugins = lib.mapAttrsToList (
    spec: hash:
    let
      parsed = parseNpmSpec spec;
    in
    parsed
    // {
      tarball = fetchurl {
        inherit (parsed) url;
        inherit hash;
      };
    }
  ) hashes;
in
# Pre-fetch the global dprint npm plugin tarballs via standard fetchurl and unpack them
# into dprint's cache/npm layout so offline boots (such as the recovery Live ISO) can
# format without network access while keeping config/dprint/dprint.jsonc unchanged.
#
# Why standard fetchurl + hashes.json instead of a custom FOD running `dprint install`?
# Custom FODs trip `iets`'s `[fod]` lint (all = "error" in iets.toml) because running
# arbitrary commands with network access is less reproducible than standard fetchers.
# Legacy URL plugins cannot be cached here because dprint compiles them directly into
# CPU-specific .cwasm files without keeping raw .wasm files under cache/npm.
stdenvNoCC.mkDerivation (finalAttrs: {
  pname = "dprint-global-plugin-cache";
  version = "0.1.0";

  dontUnpack = true;
  dontConfigure = true;
  dontInstall = true;

  nativeBuildInputs = [
    gnutar
    gzip
  ];

  # Extract each npm tarball into cache/npm/registry.npmjs.org/<pkg>@<ver> and write
  # .dprint-npm-meta.json with the tarball SHA-256 hex that dprint expects for offline
  # cache hits.
  buildPhase = ''
    runHook preBuild

    mkdir --parents "$out/npm/registry.npmjs.org"
    ${lib.concatMapStringsSep "\n" (p: ''
      dest="$out/npm/registry.npmjs.org/${p.pkgVer}"
      mkdir --parents "$dest"
      tar --extract --gzip --strip-components=1 --directory="$dest" --file="${p.tarball}"
      checksum="$(sha256sum "${p.tarball}" | cut --delimiter=' ' --fields=1)"
      printf '{"tarballChecksum":"%s"}' "$checksum" > "$dest/.dprint-npm-meta.json"
    '') plugins}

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

{
  pkgs,
  nixpkgs,
  system,
  outputs,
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
      name = "ibus";
      upstream = upstreamPkgs.ibus.version;
      minVersion = "1.5.35";
      target = "overlays/overrides/ibus.nix and overlays/overrides/ibusMinimal.nix";
    }
    {
      name = "helix";
      upstream = upstreamPkgs.helix.version;
      minVersion = "26";
      target = "home-manager/helix-lsp.nix (language-server.rumdl)";
    }
    {
      name = "leaf-markdown-viewer";
      upstream = upstreamPkgs.leaf-markdown-viewer.version;
      minVersion = systemPackages.leaf-markdown-viewer.version;
      target = "pkgs/by-name/le/leaf-markdown-viewer";
    }
  ];

  # nixpkgs keeps a removed-package throw alias for lanzaboote-tool, so check
  # lanzaboote-uefi-stub (added in NixOS/nixpkgs#496059) or a non-throwing tool.
  lanzabooteInNixpkgs =
    upstreamPkgs ? lanzaboote-uefi-stub
    || (
      upstreamPkgs ? lanzaboote-tool && (builtins.tryEval upstreamPkgs.lanzaboote-tool.version).success
    );

  staleWorkaroundErrors =
    (lib.pipe staleWorkaroundRules [
      (builtins.filter (rule: lib.versionAtLeast rule.upstream rule.minVersion))
      (map (
        rule:
        "Drop ${rule.target}: nixpkgs now provides ${rule.name} ${rule.upstream} (>= ${rule.minVersion})"
      ))
    ])
    ++ (lib.optional lanzabooteInNixpkgs "Check flake.nix (inputs.lanzaboote): nixpkgs now provides lanzaboote packages (NixOS/nixpkgs#496059)");
in
{
  pkgs-list-exists =
    lib.throwIf (missingPackages != [ ])
      "pkgs/list.json references unknown packages: ${lib.concatStringsSep ", " missingPackages}"
      (pkgs.runCommandLocal "check-pkgs-list-exists" { } "touch $out");

  pkgs-list-unfree-sync =
    lib.throwIf (unfreeSyncErrors != [ ])
      "pkgs/list.json unfree mismatch:\n- ${lib.concatStringsSep "\n- " unfreeSyncErrors}"
      (pkgs.runCommandLocal "check-pkgs-list-unfree-sync" { } "touch $out");

  go-toolchain-sync =
    lib.throwIf (goVersionErrors != [ ])
      "Go toolchain version mismatch:\n- ${lib.concatStringsSep "\n- " goVersionErrors}"
      (pkgs.runCommandLocal "check-go-toolchain-sync" { } "touch $out");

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
}

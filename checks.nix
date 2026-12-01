{
  pkgs,
  system,
  outputs,
}:

let
  inherit (pkgs) lib;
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
}

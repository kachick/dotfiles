{ nixpkgs }:
final: _prev: {
  local =
    let
      byNameDir = ../pkgs/by-name;
      packageArgs = {
        p = { inherit nixpkgs; };
      };
    in
    final.lib.pipe byNameDir [
      builtins.readDir
      builtins.attrNames
      (builtins.concatMap (
        prefix:
        let
          prefixDir = byNameDir + "/${prefix}";
        in
        final.lib.pipe prefixDir [
          builtins.readDir
          builtins.attrNames
          (map (name: {
            inherit name;
            value = final.callPackage (prefixDir + "/${name}/package.nix") (packageArgs.${name} or { });
          }))
        ]
      ))
      builtins.listToAttrs
    ];
}

{ nixpkgs }:
final: _prev: {
  local =
    let
      byNameDir = ../pkgs/by-name;
      entries = final.lib.pipe byNameDir [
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
              path = prefixDir + "/${name}/package.nix";
            }))
          ]
        ))
      ];
      localPackageNames = map (entry: entry.name) entries;
      # Read only attribute keys from pinned.nix without evaluating flake inputs or _prev values.
      pinnedPackageNames = builtins.attrNames (
        (import ./pinned.nix {
          kanata-tray = null;
          ghadiag = null;
          home-manager = null;
        } { } { }).pinned
      );
      localCallPackage = final.lib.callPackageWith (
        final
        // {
          go_1_27 = final.pinned.go_1_27;
          buildGo127Module = final.buildGo127Module.override {
            go = final.pinned.go_1_27;
          };
        }
      );
      packageArgs = {
        p = {
          inherit
            nixpkgs
            localPackageNames
            pinnedPackageNames
            ;
        };
      };
    in
    builtins.listToAttrs (
      map (entry: {
        inherit (entry) name;
        value = localCallPackage entry.path (packageArgs.${entry.name} or { });
      }) entries
    );
}

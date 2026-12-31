{ nixpkgs }:
final: _prev: {
  local =
    let
      byNameDir = ../pkgs/by-name;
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
        git-x = {
          betterleaks = final.local.betterleaks;
        };
        p = { inherit nixpkgs; };
        unlock-ssh-keys = {
          openssh = final.pinned.openssh_10_7;
        };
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
            value = localCallPackage (prefixDir + "/${name}/package.nix") (packageArgs.${name} or { });
          }))
        ]
      ))
      builtins.listToAttrs
    ];
}

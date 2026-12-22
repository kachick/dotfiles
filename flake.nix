{
  description = "kachick's dotfiles that can be placed in the public repository";

  nixConfig = {
    extra-substituters = [
      "https://cache.kachick.dev"
      "https://kachick.cachix.org"
    ];
    extra-trusted-public-keys = [
      "cache.kachick.dev-1:qxT+mjqH5A1VvQ/piD14E7heonmzkIPvati+dndwYFY="
      "kachick.cachix.org-1:7giZGKW03gPFkbde09JNpDKCbDGGwBuU/Z11W/jUtEQ="
    ];
  };

  inputs = {
    # Why prefer channels.nixos.org rather than GitHub?
    #   - Avoid rate limit
    #   - nixos.org distributing tar.xz is smaller than GitHub's zip
    #   - nixos.org distributing tar.xz might ensure stable binary caches
    # See https://github.com/kachick/dotfiles/issues/1262#issuecomment-3302717297 for details
    #
    # Candidate channels
    #   - https://github.com/kachick/anylang-template/issues/17
    #   - https://discourse.nixos.org/t/differences-between-nix-channels/13998
    # How to update the revision
    #   - Run `task update` instead of direct `nix flake update` to keep transitive follows deduplicated via flake-edit
    #
    # Why track only rolling release?: https://github.com/kachick/dotfiles/issues/1787
    nixpkgs.url = "https://channels.nixos.org/nixos-unstable/nixexprs.tar.zst";
    home-manager = {
      url = "github:nix-community/home-manager";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    nixos-wsl = {
      url = "github:nix-community/NixOS-WSL";
      inputs.nixpkgs.follows = "nixpkgs";
      # NixOS-WSL only uses flake-compat for legacy non-flake shims.
      inputs.flake-compat.follows = "";
    };

    # Why prefer tracking the default branch rather than a release tag?
    # Upstream (astro/microvm-nix) has not issued any new git tags since v0.5.0 in April 2024.
    microvm = {
      url = "github:microvm-nix/microvm.nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Why track lanzaboote as an external flake input?
    # NixOS/nixpkgs#496059 (lanzaboote-tool/uefi-stub) has not reached nixos-unstable yet,
    # and the NixOS module still lives upstream. checks.nix flags when nixpkgs catches up.
    lanzaboote = {
      url = "github:nix-community/lanzaboote/v1.2.0";
      inputs.nixpkgs.follows = "nixpkgs";
      # Only used by upstream devShell/checks.
      inputs.pre-commit.follows = "";
    };

    kanata-tray = {
      url = "github:kachick/kanata-tray/cgo-disabled";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    ghadiag = {
      url = "github:kachick/ghadiag";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      home-manager,
      kanata-tray,
      ghadiag,
      ...
    }@inputs:
    let
      inherit (self) outputs;

      overlays = import ./overlays {
        inherit
          nixpkgs
          kanata-tray
          ghadiag
          home-manager
          ;
      };

      mkPkgs = system: import nixpkgs { inherit system overlays; };

      # Candidates: https://github.com/NixOS/nixpkgs/blob/nixos-26.11/lib/systems/flake-systems.nix
      forAllSystems =
        f:
        nixpkgs.lib.genAttrs
          (nixpkgs.lib.intersectLists [ "x86_64-linux" ] nixpkgs.lib.systems.flakeExposed)
          (
            system:
            f {
              inherit system;
              pkgs = mkPkgs system;
            }
          );
    in
    {
      formatter = forAllSystems (
        { pkgs, ... }:
        pkgs.writeShellScriptBin "dprint-fmt" ''
          exec "${pkgs.lib.getExe pkgs.dprint}" fmt "$@"
        ''
      );

      devShells = forAllSystems ({ pkgs, ... }: import ./devShells.nix { inherit pkgs nixpkgs; });

      checks = forAllSystems (
        { pkgs, system }:
        import ./checks.nix {
          inherit
            pkgs
            nixpkgs
            system
            inputs
            outputs
            overlays
            ;
        }
      );

      packages = forAllSystems (
        { system, ... }:
        import ./packages.nix {
          inherit
            nixpkgs
            system
            overlays
            outputs
            self
            ;
        }
      );

      nixosConfigurations = import ./nixos {
        inherit
          nixpkgs
          inputs
          outputs
          overlays
          ;
      };

      homeConfigurations = import ./home-manager {
        inherit
          home-manager
          mkPkgs
          nixpkgs
          outputs
          ;
      };

      overlays = {
        default = nixpkgs.lib.composeManyExtensions overlays;
      };

      nixosModules = import ./nixos/modules { inherit inputs; };

      homeManagerModules = import ./home-manager/modules { inherit overlays; };
    };
}

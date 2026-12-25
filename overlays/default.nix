{
  nixpkgs,
  ghadiag,
  home-manager,
}:
[
  (import ./local.nix { inherit nixpkgs; })
  (import ./pinned.nix {
    inherit
      ghadiag
      home-manager
      ;
  })
  (import ./overrides { })
]

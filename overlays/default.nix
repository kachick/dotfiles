{
  nixpkgs,
  kanata-tray,
  ghadiag,
  iets,
  home-manager,
}:
[
  (import ./local.nix { inherit nixpkgs; })
  (import ./pinned.nix {
    inherit
      kanata-tray
      ghadiag
      iets
      home-manager
      ;
  })
  (import ./overrides { })
]

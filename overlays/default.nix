{
  nixpkgs,
  kanata-tray,
  ghadiag,
  home-manager,
}:
[
  (import ./local.nix { inherit nixpkgs; })
  (import ./pinned.nix {
    inherit
      kanata-tray
      ghadiag
      home-manager
      ;
  })
  (import ./overrides { })
]

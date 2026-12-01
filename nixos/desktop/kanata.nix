{ ... }:

{
  # Left Control + Space + Esc: Force exit
  #
  # https://github.com/NixOS/nixpkgs/blob/nixos-26.05/nixos/modules/services/hardware/kanata.nix
  services.kanata = {
    enable = true;

    keyboards = {
      # Intentionally map alt to henkan/muhenkan even in JIS layouts to handle mistyping.
      # tap-hold-press: tap-next in kmonad. See https://github.com/jtroo/kanata/issues/7#issuecomment-1196236726
      all = {
        # Keep configFile instead of extraDefCfg so the same file stays shared with Windows.
        configFile = ../../config/keyboards/kanata.kbd;
      };
    };
  };
}

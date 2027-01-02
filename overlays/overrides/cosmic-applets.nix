{ prev }:

# Drop Japanese keybinding translations so Fluent falls back to the English
# source strings (`en/*.ftl`), keeping shortcut labels consistent and tracking
# upstream wording changes without hardcoding replacements.
prev.cosmic-applets.overrideAttrs (oldAttrs: {
  postPatch = (oldAttrs.postPatch or "") + ''
    sed --in-place --regexp-extended \
      '/^[a-z0-9-]+-shortcut[[:space:]]*=/d' \
      cosmic-applet-power/i18n/ja/cosmic_applet_power.ftl
    sed --in-place --regexp-extended \
      '/^(super|shift|arrow-keys)[[:space:]]*=/d' \
      cosmic-applet-tiling/i18n/ja/cosmic_applet_tiling.ftl
  '';
})

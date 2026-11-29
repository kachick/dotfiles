{
  config,
  pkgs,
  lib,
  ...
}:

let
  normalUsers = lib.pipe config.users.users [
    (lib.filterAttrs (_: user: user.isNormalUser))
    lib.attrNames
  ];
in
{
  # Assign a one-time random avatar from GNOME's stock faces to normal users
  # who do not have an avatar yet.
  #
  # WHY activationScript instead of systemd.tmpfiles.rules:
  # - tmpfiles `L+`/`f+` overwrites manual changes made later by the user.
  # - Picking among the least-used faces (matched by SHA-256) avoids duplicate
  #   avatars across users without persisting extra state.
  system.activationScripts.assignUserAvatars = {
    deps = [ "users" ];
    text = lib.optionalString (normalUsers != [ ]) ''
      ${lib.getExe pkgs.local.nixos-helper} assign-user-avatars \
        ${pkgs.gnome-control-center}/share/pixmaps/faces \
        /var/lib/AccountsService \
        ${lib.escapeShellArgs normalUsers}
    '';
  };
}

{
  config,
  pkgs,
  ...
}:

let
  # Skip pam_u2f on remote sessions (such as SSH) so sudo falls straight back to
  # password authentication instead of blocking on a physical touch at the host.
  # Reading /proc/self/sessionid avoids depending on env vars reset by sudoers.
  isRemoteSession = pkgs.writeShellScript "pam-is-remote-session" ''
    session_id=$(< /proc/self/sessionid)
    case "$session_id" in
      "" | 4294967295) exit 1 ;;
    esac
    session_file="/run/systemd/sessions/$session_id"
    [ -r "$session_file" ] || exit 1
    while IFS= read -r line; do
      if [ "$line" = "REMOTE=1" ]; then
        exit 0
      fi
    done < "$session_file"
    exit 1
  '';

  mkSkipRemoteRule = order: {
    inherit order;
    control = "[success=1 default=ignore]";
    modulePath = "${pkgs.pam}/lib/security/pam_exec.so";
    args = [
      "quiet"
      "quiet_log"
      "${isRemoteSession}"
    ];
  };
in
{
  # Expose pamu2fcfg for generating /etc/u2f_keys.
  environment.systemPackages = [ pkgs.pam_u2f ];

  # Keep security.pam.u2f.enable false and opt in per service so non-interactive
  # or web-based services such as cockpit and sshd do not prompt for local touch.
  security.pam.u2f = {
    control = "sufficient";
    settings = {
      # Keep mappings root-owned under /etc instead of ~/.config so unprivileged
      # processes cannot add keys to hijack sudo.
      authfile = "/etc/u2f_keys";
      # Use a host-independent origin so one /etc/u2f_keys mapping can be reused across hosts.
      origin = "pam://dotfiles";
      pinverification = 1;
      userpresence = 1;
      cue = true;
    };
  };

  security.pam.services = {
    # Covers GDM login, GNOME lock screen (via gdm-password substack), and local TTYs.
    login.u2fAuth = true;

    # Covers the COSMIC lock screen, which uses its own PAM service instead of login.
    # Place pam_u2f after pam_fprintd to match polkit-1 and sudo.
    # Upstream cosmic-greeter does not restart PAM on late hardware token plug-in
    # (https://github.com/pop-os/cosmic-greeter/issues/31); overlays/overrides/cosmic-greeter.nix
    # patches the locker to show the active prompt label and restart PAM on hidraw plug-in or Escape.
    cosmic-greeter = {
      u2fAuth = true;
      rules.auth.u2f.order = config.security.pam.services.cosmic-greeter.rules.auth.fprintd.order + 10;
    };

    # Covers GUI privilege escalation prompts.
    # Place pam_u2f after pam_fprintd so hosts with fingerprint readers try
    # fingerprint -> U2F -> password.
    polkit-1 = {
      u2fAuth = true;
      rules.auth.u2f.order = config.security.pam.services.polkit-1.rules.auth.fprintd.order + 10;
    };

    sudo = {
      u2fAuth = true;
      rules.auth = {
        u2f.order = config.security.pam.services.sudo.rules.auth.fprintd.order + 10;
        skip-u2f-remote = mkSkipRemoteRule (config.security.pam.services.sudo.rules.auth.u2f.order - 1);
      };
    };

    sudo-i = {
      u2fAuth = true;
      rules.auth = {
        u2f.order = config.security.pam.services.sudo-i.rules.auth.fprintd.order + 10;
        skip-u2f-remote = mkSkipRemoteRule (config.security.pam.services.sudo-i.rules.auth.u2f.order - 1);
      };
    };
  };
}

{ ... }:

{
  # Replace standard desktop VTs with userspace kmscon so non-ASCII text
  # (Japanese logs, Markdown, file names) renders without the kernel VT
  # 512-glyph limit. Keep nixos/console.nix intact as the TERM=linux fallback
  # for initrd, rescue shells, and non-desktop hosts.
  #
  # https://github.com/NixOS/nixpkgs/blob/nixos-26.11/nixos/modules/services/ttys/kmscon.nix
  services.kmscon = {
    enable = true;
    useXkbConfig = true;

    config = {
      # Keep CPU-based drm2d instead of OpenGL ES (drm3d) so recovery VTs stay
      # usable even when GPU 3D drivers or Mesa break.
      hwaccel = false;

      # Match the monospace font already installed in ./font.nix and desktop terminals.
      # Prepend spacing=90 (FC_DUAL) so Fontconfig picks Regular instead of Bold:
      # PlemolJPConsoleNF-Bold.ttf lacks an FC_SPACING tag and otherwise outranks
      # Regular when kmscon appends FC_CHARCELL/FC_MONO/FC_DUAL.
      font-name = "PlemolJP Console NF:spacing=90";

      blink = false;
      natural-scrolling = true;

      # Apply Iceberg Dark to avoid unreadable default ANSI blue (see GH-660).
      palette = "custom";
      palette-background = "22, 24, 33";
      palette-foreground = "198, 200, 209";
      palette-black = "30, 33, 50";
      palette-red = "226, 120, 120";
      palette-green = "180, 190, 130";
      palette-yellow = "226, 164, 120";
      palette-blue = "132, 160, 198";
      palette-magenta = "160, 147, 199";
      palette-cyan = "137, 184, 194";
      palette-light-grey = "198, 200, 209";
      palette-dark-grey = "107, 112, 137";
      palette-light-red = "233, 137, 137";
      palette-light-green = "192, 202, 142";
      palette-light-yellow = "233, 177, 137";
      palette-light-blue = "145, 172, 209";
      palette-light-magenta = "173, 160, 211";
      palette-light-cyan = "149, 196, 206";
      palette-white = "210, 212, 222";
    };
  };
}

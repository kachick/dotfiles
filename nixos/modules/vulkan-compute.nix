{ pkgs, ... }:
{
  # Opt-in host capability for local Vulkan compute workloads (e.g. llama.cpp / VLM).
  #
  # WHY NOT a global nixpkgs overlay replacing `pkgs.llama-cpp`:
  # Referencing the top-level `pkgs.llama-cpp-vulkan` directly hits cache.nixos.org
  # without rebuilding unrelated dependents or risking infinite recursion.

  # Ensure Mesa/RADV and other Vulkan ICDs are installed even on headless hosts
  # that do not import desktop modules.
  hardware.graphics.enable = true;

  home-manager.sharedModules = [
    ../../home-manager/llama-options.nix
    {
      dotfiles.llama-cpp.package = pkgs.llama-cpp-vulkan;
    }
  ];
}

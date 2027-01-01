{
  lib,
  pkgs,
  ...
}:
{
  # Kept separate from plamo.nix so NixOS modules (such as vulkan-compute.nix)
  # can safely set these options via home-manager.sharedModules even for users
  # who do not import dev.nix / plamo.nix.
  options.dotfiles.llama-cpp = {
    enable = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = "Enable the local PLaMo translation CLI and background llama-plamo service.";
    };

    package = lib.mkPackageOption pkgs "llama-cpp" { };

    plamoDevice = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "none";
      description = ''
        Optional `--device` value passed to the `llama-plamo` server.
        Leave null to use the package default (BLAS on CPU builds, GPU offload on Vulkan builds).
        Set to `"none"` to keep translation on CPU when a Vulkan build is installed on an iGPU where token generation is slower than CPU.
      '';
    };
  };
}

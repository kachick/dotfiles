{
  config,
  pkgs,
  lib,
  ...
}:
let
  cfg = config.dotfiles.llama-cpp;
  deviceFlag = lib.optionalString (cfg.plamoDevice != null) " --device ${cfg.plamoDevice}";
  modelPath = "${config.xdg.cacheHome}/plamo/models/plamo-3-translate-0.8b-Q4_K_M.gguf";
in
{
  imports = [ ./llama-options.nix ];

  config = lib.mkIf cfg.enable {
    home.packages = [
      # PLaMo-3 tokenizer ('plamo3') requires llama.cpp v0.8.0+
      cfg.package
      pkgs.local.plamo
    ];

    # Background server for local translation using PLaMo-3-Translate 0.8B.
    systemd.user.services.llama-plamo = {
      Unit = {
        Description = "PLaMo-3-Translate 0.8B server via llama.cpp";
      };

      Service = {
        Type = "simple";
        # Download and SHA-256 verify the pinned GGUF at runtime into ~/.cache/plamo/models/
        # so the unfree ~546 MiB weights stay out of the Nix store and public CI caches.
        ExecStartPre = "${lib.getExe pkgs.local.plamo} ensure-model --path ${modelPath}";
        # Allow enough time for the initial ~546 MiB download on slow connections.
        TimeoutStartSec = "15min";
        # --parallel 4 --ctx-size 8192 --kv-unified: Provide 4 parallel slots sharing a unified KV buffer for concurrent requests and lookahead prefetching.
        # --flash-attn on: Enable Flash Attention to speed up prompt and batch evaluation.
        # WHY NOT -t / -tb: llama-server detects physical CPU cores automatically at runtime, which works across hosts with different core counts (e.g. 6-core laptops and 8-core desktops).
        # WHY NOT port 8080: Port 8080 is commonly used by local web development servers; 18080 avoids conflicts.
        ExecStart = "${lib.getExe' cfg.package "llama-server"} --model ${modelPath} --host 127.0.0.1 --port 18080 --ctx-size 8192 --parallel 4 --kv-unified --flash-attn on${deviceFlag}";
        # WHY NOT Restart = "on-failure": Keep startup simple; fail once if offline before the first model download, instead of retrying in the background.
        Restart = "no";
      };

      Install = {
        WantedBy = [ "default.target" ];
      };
    };

    # Clean up cached plamo/trans and git-x translations untouched for 30 days.
    # Callers refresh mtime on cache hits so frequently used translations stay cached.
    systemd.user.tmpfiles.rules = [
      "e %C/plamo/translations - - - 30d"
    ];
  };
}

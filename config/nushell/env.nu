# Don't use absolute path even if used in NixOS. To share same config in Windows
$env.EDITOR = "hx"
# Keep VISUAL as a string so external commands receive it; Nushell drops list env vars when spawning child processes.
if $nu.os-info.name == "linux" {
  $env.VISUAL = "zeditor --wait"
} else {
  $env.VISUAL = "code --wait"
}

# Home Manager pre-generates these on NixOS; only generate when missing (e.g. Windows) to avoid startup write races.
let autoload_dir = ($nu.data-dir | path join "vendor/autoload")
let starship_autoload = ($autoload_dir | path join "starship.nu")
let zoxide_autoload = ($autoload_dir | path join "zoxide.nu")

if not ($starship_autoload | path exists) {
  mkdir $autoload_dir
  starship init nu | save --force $starship_autoload
}

if not ($zoxide_autoload | path exists) {
  mkdir $autoload_dir
  zoxide init nushell | save --force $zoxide_autoload
}

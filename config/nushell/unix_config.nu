# Required for sourcing even if empty

alias sudoc = sudo --preserve-env=PATH env

def --env --wrapped gx [...args: string] {
  let target = (^git-x menu ...$args | str trim)
  if ($target | is-not-empty) {
    cd $target
  }
}

$env.config.keybindings = ($env.config.keybindings | append {
  name: git_x_menu
  modifier: control
  keycode: char_g
  mode: [emacs, vi_normal, vi_insert]
  event: { send: ExecuteHostCommand, cmd: "gx" }
})

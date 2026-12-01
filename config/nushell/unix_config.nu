# Required for sourcing even if empty

alias sudoc = sudo --preserve-env=PATH env

# Why a flag on gx instead of a Ctrl-X action inside `git x menu`:
# Dumping shell history into `git x menu` would run on every normal `gx` / Ctrl-G launch even when unused.
def --env --wrapped gx [...args: string] {
  if (($args | is-not-empty) and (($args | first) == "--commit-from-history")) {
    history | get command | reverse | uniq | str join "\n" | ^git-x commit-from-history ...($args | skip 1)
    return
  }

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

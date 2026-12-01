# Required for sourcing even if empty

alias sudoc = sudo --preserve-env=PATH env

# Keep --commit-from-history alongside the Ctrl-X menu action while evaluating the menu flow.
# Why the menu returns a token instead of reading shell history upfront:
# Dumping shell history before `git x menu` would run on every normal `gx` / Ctrl-G launch even when unused.
def --env --wrapped gx [...args: string] {
  if (($args | is-not-empty) and (($args | first) == "--commit-from-history")) {
    history | get command | reverse | uniq | str join "\n" | ^git-x commit-from-history ...($args | skip 1)
    return
  }

  let target = (^git-x menu ...$args | str trim)
  if ($target == ":commit-from-history") {
    history | get command | reverse | uniq | str join "\n" | ^git-x commit-from-history
    return
  }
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

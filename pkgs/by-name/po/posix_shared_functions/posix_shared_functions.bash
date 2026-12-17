# Keep compatibility with both bash and zsh even though the `.bash` extension tells shellcheck to lint as bash.
# Shellcheck does not support targeting multiple shells, and `.sh` or `.dash` do not cover modern shell features.
# Also sourced system-wide on NixOS (including root shells), so keep user UI hooks such as herdr out of this file.

# How to stop blinking cursor in Linux console?
# => https://web.archive.org/web/20220318101402/https://nutr1t07.github.io/post/disable-cursor-blinking-on-linux-console/
disable_blinking_cursor() {
	printf '\033[?16;5;140c'
}

adjust_to_linux_vt() {
	avoid_tofu
	disable_blinking_cursor
}

# Why diceware instead of gopass pwgen:
# Use the local zero-dependency diceware binary so essential/server shells get readable temp directory names without pulling in encryption tools.
cdtemp() {
	if [ $# -ge 1 ]; then
		case "$1" in
		"" | -* | */*)
			echo "Invalid prefix for cdtemp: $1" >&2
			return 2
			;;
		esac
	fi

	local words template dir
	words="$('@diceware@' --words 2 --count 1)" || return 1
	if [ $# -lt 1 ]; then
		template="cdtemp.${words}.XXX"
	else
		template="cdtemp.$1.${words}.XXX"
	fi

	dir="$('@coreutils@/bin/mktemp' --tmpdir --directory -- "$template")" || return 1
	cd -- "$dir" || return 1
}

cdnix() {
	if [ $# -lt 1 ]; then
		echo "Specify Nix injected command you want to dive" >&2
		return 2
	fi
	# TODO: Check Nix or not
	local cmd resolved
	cmd="$(command -v -- "$1")" || return 1
	resolved="$('@coreutils@/bin/readlink' --canonicalize -- "$cmd")" || return 1
	cd -- "$('@coreutils@/bin/dirname' -- "$('@coreutils@/bin/dirname' -- "$resolved")")" || return 1
}

avoid_tofu() {
	export LANG=C
	export STARSHIP_CONFIG='@starship@/share/starship/presets/plain-text-symbols.toml'
	export ZELLIJ_CONFIG_FILE="${XDG_CONFIG_HOME:-$HOME/.config}/zellij/simplified-ui.kdl"
}

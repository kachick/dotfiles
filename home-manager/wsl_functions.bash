# shellcheck shell=bash
# Shared between bash and zsh for WSL environments; see posix_shared_functions.bash for conventions.

cdwin() {
	if [ $# -lt 1 ]; then
		echo "Specify a Windows path to move to"
		return 2
	fi

	local target
	target="$(wslpath "$1")" || return 1
	cd "$target" || return 1
}

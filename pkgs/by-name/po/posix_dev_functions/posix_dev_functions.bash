# shellcheck shell=bash
# Shared between bash and zsh for development environments; see posix_shared_functions.bash for conventions.

# Why a flag on gx instead of a Ctrl-X action inside `git x menu`:
# Piping `fc` into `git x menu` would dump shell history on every normal `gx` / Ctrl-G launch even when unused.
gx() {
	if [ "${1-}" = "--commit-from-history" ]; then
		shift
		fc -nrl 1 | '@git_x@' commit-from-history "$@"
		return
	fi

	local target
	target="$('@git_x@' menu "$@")" || return 1
	if [ -n "$target" ]; then
		cd "$target" || return 1
	fi
}

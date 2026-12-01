# shellcheck shell=bash
# Shared between bash and zsh for development environments; see posix_shared_functions.bash for conventions.

# Keep --commit-from-history alongside the Ctrl-X menu action while evaluating the menu flow.
# Why the menu returns a token instead of reading shell history upfront:
# Piping `fc` before `git x menu` would run on every normal `gx` / Ctrl-G launch even when unused.
gx() {
	if [ "${1-}" = "--commit-from-history" ]; then
		shift
		fc -nrl 1 | '@git_x@' commit-from-history "$@"
		return
	fi

	local target
	target="$('@git_x@' menu "$@")" || return 1
	if [ "$target" = ":commit-from-history" ]; then
		fc -nrl 1 | '@git_x@' commit-from-history
		return
	fi
	if [ -n "$target" ]; then
		cd "$target" || return 1
	fi
}

# https://brush.sh/how-tos/configuration/#brushrc

# - We can't simply use $BRUSH_VERSION for this purpose because of it is a shell variable.
#   Starship can only handle environment variables in env_var module.
# - Remember remaining this even if you run bash/zsh on brush. SHLVL helps it.
# - Don't set built-in $STARSHIP_SHELL variable, remaining on bash should be reasonable for now
export STARSHIP_BRUSH_INDICATOR='brush'

# Guard history against secrets via PROMPT_COMMAND because brush has no zshaddhistory hook.
# brush keeps session history in memory until exit, so deleting the tail entry here keeps it out of HISTFILE too.
_brush_update_last_histnum() {
	local entry rest
	entry="$(history 1)"
	if [[ -z "$entry" ]]; then
		_brush_last_checked_histnum=""
		return 0
	fi
	rest="${entry#"${entry%%[! ]*}"}"
	_brush_last_checked_histnum="${rest%%[[:space:]]*}"
}

_brush_filter_history() {
	local -r rc=$?
	local entry rest num cmd
	entry="$(history 1)"
	[[ -n "$entry" ]] || return "$rc"

	rest="${entry#"${entry%%[! ]*}"}"
	num="${rest%%[[:space:]]*}"
	if [[ -z "$num" || "$num" == "${_brush_last_checked_histnum:-}" ]]; then
		return "$rc"
	fi

	cmd="${rest#"$num"}"
	cmd="${cmd#"${cmd%%[! ]*}"}"
	if [[ -n "$cmd" ]] && ! '@betterleaks@' stdin <<<"$cmd" >/dev/null 2>&1; then
		history -d "$num" 2>/dev/null || true
		# Re-read the tail number because the next command reuses the deleted slot number.
		_brush_update_last_histnum
	else
		_brush_last_checked_histnum="$num"
	fi

	return "$rc"
}

# Seed with the pre-existing tail entry so startup does not scan or delete prior session history.
_brush_update_last_histnum

if [[ "${PROMPT_COMMAND:-}" != *_brush_filter_history* ]]; then
	PROMPT_COMMAND="${PROMPT_COMMAND:+${PROMPT_COMMAND%;};}_brush_filter_history"
fi

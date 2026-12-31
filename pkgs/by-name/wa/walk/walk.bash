can_use_mddog() {
	if [ -n "${ZELLIJ:-}" ] || [ -n "${TMUX:-}" ]; then
		return 1
	fi

	case "${TERM:-}" in
	linux | dumb | "")
		return 1
		;;
	xterm-kitty | xterm-ghostty)
		return 0
		;;
	esac

	case "${TERM_PROGRAM:-}" in
	ghostty | WezTerm | iTerm.app)
		return 0
		;;
	esac

	[ -n "${KITTY_WINDOW_ID:-}" ] ||
		[ -n "${GHOSTTY_RESOURCES_DIR:-}" ] ||
		[ -n "${WEZTERM_EXECUTABLE:-}" ] ||
		[ -n "${ITERM_SESSION_ID:-}" ] ||
		[ -n "${KONSOLE_VERSION:-}" ]
}

if [ $# -ge 1 ]; then
	query="$1"
	shift
else
	query=""
fi

fzf_args=()
if [[ "$query" == " "* ]]; then
	fzf_args+=(--bind 'start:beginning-of-line')
fi

# Don't use $PWD to avoid printing needless absolute path for current directory
# So use '.' or fd command defaults
path=$(
	fd --type f --hidden --follow --exclude .git -- . "$@" |
		fzf --query "$query" "${fzf_args[@]}" \
			--with-shell 'bash -c' \
			--preview 'preview -- {}' \
			--preview-window 'right,60%,~3'
) || exit $?

case "$path" in
*.md | *.markdown)
	if can_use_mddog; then
		exec mdd -- "$path"
	fi
	exec leaf -- "$path"
	;;
*)
	exec "$EDITOR" -- "$path"
	;;
esac

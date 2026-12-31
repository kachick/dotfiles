if [ "${1:-}" = "--" ]; then
	shift
fi
path="$1"

IFS='; ' read -r -a mime <<<"$(file --dereference --brief --mime -- "$path")"

case "${mime[0]}" in
text/html)
	cha -- "$path"
	;;
text/*)
	bat --color=always -- "$path"
	;;
inode/directory)
	la --color=always -- "$path"
	;;
application/x-executable)
	hexyl --color=always -- "$path" | less --RAW-CONTROL-CHARS
	;;
# image/*)
# # TODO: Support images/PDF after using sixel supported terminals for main. Alacritty isn't
# # https://github.com/alacritty/alacritty/issues/910
# 	img2sixel "$path"
# 	;;
*)
	printf "mime-type: %s\n" "${mime[0]}"

	case "${mime[1]:-}" in
	charset=binary)
		hexyl --color=always -- "$path" | less --RAW-CONTROL-CHARS
		;;
	*)
		bat --color=always -- "$path"
		;;
	esac
	;;
esac

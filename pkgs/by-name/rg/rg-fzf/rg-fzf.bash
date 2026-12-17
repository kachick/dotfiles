# Imported from https://github.com/junegunn/fzf/blob/6444cc7905a5459b5346d069ec2465df83b82793/ADVANCED.md#L468-L501

# Switch between Ripgrep mode and fzf filtering mode (CTRL-T)
tmp_dir=$(mktemp --directory)
trap 'rm --recursive --force -- "$tmp_dir"' EXIT
export RG_FZF_TMPDIR="$tmp_dir"

RG_PREFIX="rg --column --line-number --no-heading --color=always --smart-case -- "
INITIAL_QUERY="${*:-}"
# Use reverse for same order of list and preview
# shellcheck disable=SC2016
fzf --reverse --ansi --disabled --query "$INITIAL_QUERY" \
	--bind "start:reload:$RG_PREFIX {q}" \
	--bind "change:reload:sleep 0.1; $RG_PREFIX {q} || true" \
	--bind 'ctrl-t:transform:[[ ! $FZF_PROMPT =~ ripgrep ]] &&
      echo "rebind(change)+change-prompt(1. ripgrep> )+disable-search+transform-query:printf %s \{q} > \"\$RG_FZF_TMPDIR/f\"; cat -- \"\$RG_FZF_TMPDIR/r\" 2>/dev/null || true" ||
      echo "unbind(change)+change-prompt(2. fzf> )+enable-search+transform-query:printf %s \{q} > \"\$RG_FZF_TMPDIR/r\"; cat -- \"\$RG_FZF_TMPDIR/f\" 2>/dev/null || true"' \
	--color "hl:-1:underline,hl+:-1:underline:reverse" \
	--prompt '1. ripgrep> ' \
	--delimiter : \
	--header 'CTRL-T: Switch between ripgrep/fzf' \
	--preview 'bat --color=always --highlight-line {2} -- {1}' \
	--preview-window 'up,60%,border-bottom,+{2}+3/3,~3' \
	--bind 'enter:become("$EDITOR" -- {1}:{2}:{3})'

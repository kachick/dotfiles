#!/usr/bin/env -S bash

set -euo pipefail

build() {
	local force=false
	while [[ $# -gt 0 ]]; do
		case "$1" in
		--force)
			force=true
			shift 1
			;;
		*)
			echo "Error: Unknown option '$1'" >&2
			exit 1
			;;
		esac
	done

	local stream_path
	stream_path="$(nix build .#container-layered.passthru.stream --no-link --print-out-paths)"

	local target_image="localhost/home:latest"
	local cache_file="${XDG_CACHE_HOME:-${HOME:-/tmp}/.cache}/dotfiles/container-build-state"

	# Skip streaming the full tar archive into podman when the exact Nix stream
	# output is already loaded as localhost/home:latest.
	if [[ "$force" == false ]] && podman image exists "${target_image}" && [[ -f "${cache_file}" ]]; then
		local current_id
		current_id="$(podman image inspect --format '{{.Id}}' "${target_image}")"
		local cached_state
		cached_state="$(<"${cache_file}")"
		if [[ "${cached_state}" == "${stream_path} ${current_id}" ]]; then
			echo "Local image '${target_image}' is already up to date; skipping podman load."
			return 0
		fi
	fi

	"${stream_path}" | podman load

	local loaded_id
	loaded_id="$(podman image inspect --format '{{.Id}}' "${target_image}")"
	mkdir -p "$(dirname "${cache_file}")"
	printf '%s %s\n' "${stream_path}" "${loaded_id}" >"${cache_file}"
}

build "$@"

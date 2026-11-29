#!/usr/bin/env -S bash

set -euo pipefail

print_help() {
	cat <<'EOF'
Usage: test.bash [OPTIONS] [IMAGE]

Options:
  --local [IMAGE]     Test a local image (default: localhost/home:latest)
  --ghcr <TAG>        Test ghcr.io/kachick/home:<TAG>
  --image <IMAGE>     Test a specific image directly
  -h, --help          Show this help message
EOF
}

TEST_CONTAINER_ID=""

cleanup_test_container() {
	if [[ -n "${TEST_CONTAINER_ID}" ]]; then
		podman kill "${TEST_CONTAINER_ID}" >/dev/null 2>&1 || true
		TEST_CONTAINER_ID=""
	fi
}

test_container() {
	local image="localhost/home:latest"
	local mode="local"

	while [[ $# -gt 0 ]]; do
		case "$1" in
		--ghcr)
			if [[ -z "${2:-}" ]]; then
				echo "Error: --ghcr requires a tag argument" >&2
				exit 1
			fi
			mode="ghcr"
			image="ghcr.io/kachick/home:$2"
			shift 2
			;;
		--image)
			if [[ -z "${2:-}" ]]; then
				echo "Error: --image requires an image argument" >&2
				exit 1
			fi
			mode="image"
			image="$2"
			shift 2
			;;
		--local)
			mode="local"
			if [[ -n "${2:-}" && "${2:-}" != --* ]]; then
				image="$2"
				shift 2
			else
				image="localhost/home:latest"
				shift 1
			fi
			;;
		-h | --help)
			print_help
			exit 0
			;;
		*)
			if [[ "$1" == localhost/* ]]; then
				mode="local"
			else
				mode="image"
			fi
			image="$1"
			shift 1
			;;
		esac
	done

	local -a run_args=(--detach --rm)
	if [[ "$mode" == "local" ]]; then
		if ! podman image exists "${image}"; then
			echo "Error: Local image '${image}' not found. Run 'task container:build' first." >&2
			exit 1
		fi
		run_args+=(--pull=never)
	fi

	echo "==> Testing container image: ${image}"

	trap cleanup_test_container EXIT
	TEST_CONTAINER_ID="$(podman run "${run_args[@]}" "${image}")"
	sleep 1 # Wait for systemd to be ready

	echo "==> [1/5] Checking subprocess PATH resolution for Nix profile tools"
	podman exec --user=visitor "${TEST_CONTAINER_ID}" which fd >/dev/null
	podman exec --user=visitor "${TEST_CONTAINER_ID}" sh -c 'which fd' >/dev/null
	echo "    PASS: 'fd' is found in PATH in direct and subshell invocations"

	echo "==> [2/5] Checking login shell startup for setlocale warnings"
	local shell_output
	shell_output="$(echo exit | podman exec --user=visitor --workdir=/home/visitor --env=TERM=xterm --interactive "${TEST_CONTAINER_ID}" /home/visitor/.nix-profile/bin/bash --login -i 2>&1)"
	if echo "${shell_output}" | grep -qi "cannot change locale"; then
		echo "    FAIL: setlocale warning detected in login shell startup:"
		echo "${shell_output}" | grep -i "cannot change locale"
		return 1
	fi
	echo "    PASS: No setlocale warnings in login shell startup"

	echo "==> [3/5] Checking locale environment values"
	local locale_output
	locale_output="$(podman exec --user=visitor --workdir=/home/visitor "${TEST_CONTAINER_ID}" /home/visitor/.nix-profile/bin/bash --login -c 'locale')"
	if ! echo "${locale_output}" | grep -q 'LANG=ja_JP.UTF-8'; then
		echo "    FAIL: Expected LANG=ja_JP.UTF-8, got:"
		echo "${locale_output}"
		return 1
	fi
	echo "    PASS: LANG=ja_JP.UTF-8 is correctly set"

	echo "==> [4/5] Checking Nix daemon and store access as non-root user"
	local nix_info
	nix_info="$(podman exec --user=visitor --workdir=/home/visitor "${TEST_CONTAINER_ID}" nix store info --store daemon 2>&1)"
	if ! echo "${nix_info}" | grep -q 'Trusted: 1'; then
		echo "    FAIL: Expected trusted nix-daemon connection, got:"
		echo "${nix_info}"
		return 1
	fi
	echo "    PASS: nix-daemon is active and trusts visitor"

	echo "==> [5/5] Checking container-sandbox missing-local-image error handling"
	local repo_root
	repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
	local -a sandbox_cmd=(nix run "${repo_root}#container-sandbox" --)
	if [[ -x "${repo_root}/dist/container-sandbox" ]]; then
		sandbox_cmd=("${repo_root}/dist/container-sandbox")
	fi
	local missing_output
	if missing_output="$("${sandbox_cmd[@]}" --local "localhost/nonexistent-dotfiles-test:latest" 2>&1)"; then
		echo "    FAIL: Expected container-sandbox to fail for a missing local image"
		return 1
	fi
	if ! echo "${missing_output}" | grep -q "task container:build"; then
		echo "    FAIL: Expected missing-image guidance, got:"
		echo "${missing_output}"
		return 1
	fi
	if echo "${missing_output}" | grep -q "name or ID cannot be empty"; then
		echo "    FAIL: Unexpected empty container ID error:"
		echo "${missing_output}"
		return 1
	fi
	echo "    PASS: container-sandbox fails cleanly when a local image is missing"

	echo "==> All container smoke tests passed!"
}

test_container "$@"

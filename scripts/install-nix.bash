#!/usr/bin/env bash
set -eux -o pipefail

# This script installs Nix and configures binary caches from the dotfiles flake.
# Usage:
#   curl ... | bash -s -- [REVISION | FLAKE_URI]

TARGET="${1:-main}"
if [[ "${TARGET}" == path:* || "${TARGET}" == github:* ]]; then
	TARGET_FLAKE="${TARGET}"
else
	TARGET_FLAKE="github:kachick/dotfiles/${TARGET}"
fi

# 1. Install Nix in multi-user mode
if ! command -v nix >/dev/null 2>&1; then
	echo "Installing Nix..."

	# https://github.com/NixOS/nix-installer
	# The installer will auto-detect the OS if not specified.
	# Keep trusted-users limited to root and leave build sandboxing enabled by default;
	# system-wide caches are written to /etc/nix/nix.custom.conf below.
	curl --proto '=https' --tlsv1.2 -sSf -L https://artifacts.nixos.org/nix-installer | sh -s -- install --enable-flakes \
		--extra-conf "trusted-users = root" \
		--no-confirm

	# shellcheck source=/dev/null
	if [ "$(uname)" = "Linux" ]; then
		. /etc/profile.d/nix.sh
	fi
fi

# 2. Configure binary caches into nix.custom.conf
# Run the gen-nix-cache-conf app from the flake into a temp file first so a failed
# command does not overwrite /etc/nix/nix.custom.conf with an empty file.
# NOTE: This assumes /etc/nix/nix.conf has 'include nix.custom.conf' or similar setup.
echo "Configuring binary caches from ${TARGET_FLAKE}..."
TMP_CONF="$(mktemp)"
trap 'rm -f "${TMP_CONF}"' EXIT
nix run "${TARGET_FLAKE}#gen-nix-cache-conf" >"${TMP_CONF}"
sudo install -m 0644 "${TMP_CONF}" /etc/nix/nix.custom.conf

if command -v systemctl >/dev/null 2>&1; then
	sudo systemctl restart nix-daemon
fi

echo "✅ Nix setup completed!"

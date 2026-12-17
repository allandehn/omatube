#!/bin/bash
# Omatube installer for Omarchy: trusts the signing key (shared with OmaEar and
# Shady), adds the [omatube] pacman repo, installs the package, and runs
# `omatube setup`. Updates then arrive with `omarchy update`. Safe to run again.
set -euo pipefail
KEY=AC6FF13C76D8916CCCF2DA05C3225162B5257DB4
BASE_URL=https://github.com/allandehn/omatube/releases/download
ARCH=$(uname -m)
case "$ARCH" in
    x86_64) REPO="$BASE_URL/repo" ;;
    aarch64) REPO="$BASE_URL/repo-aarch64" ;;
    *)
        echo "Unsupported architecture: $ARCH (supported: x86_64, aarch64)." >&2
        exit 1
        ;;
esac
KEYURL=https://github.com/allandehn/omaear/releases/download/repo/omaear.asc

# Skip downloading the key if it's already trusted (e.g. OmaEar or Shady was installed first).
if ! sudo pacman-key --list-keys "$KEY" >/dev/null 2>&1; then
    tmp=$(mktemp)
    trap 'rm -f "$tmp"' EXIT
    curl -fsSL "$KEYURL" -o "$tmp"
    if ! gpg --show-keys --with-colons "$tmp" 2>/dev/null | grep -q "^fpr:::::::::$KEY:"; then
        echo "Downloaded key does not match $KEY, aborting." >&2
        exit 1
    fi
    sudo pacman-key --add "$tmp"
fi
sudo pacman-key --lsign-key "$KEY" >/dev/null

if ! grep -q '^\[omatube\]' /etc/pacman.conf; then
    printf '\n[omatube]\nServer = %s\n' "$REPO" | sudo tee -a /etc/pacman.conf >/dev/null
elif [[ $ARCH == aarch64 ]] && grep -qxF "Server = $BASE_URL/repo" /etc/pacman.conf; then
    echo "Migrating [omatube] repository URL in /etc/pacman.conf to $REPO..."
    sudo sed -i "s|^Server = $BASE_URL/repo\$|Server = $REPO|" /etc/pacman.conf
fi
sudo pacman -Sy
omarchy pkg add omatube
omatube setup
echo "Omatube is installed and configured. Press Super+Shift+Y with a YouTube URL copied."

#!/bin/bash
# Omatube installer for Omarchy: trusts the signing key (shared with OmaEar and
# Shady), adds the [omatube] pacman repo, installs the package, and runs
# `omatube setup`. Updates then arrive with `omarchy update`. Safe to run again.
set -euo pipefail

migrate_pacman_conf_aarch64() {
    local conf=$1 old_url=$2 new_url=$3
    [[ -f $conf ]] || return 0

    local tmp
    tmp=$(mktemp)
    if ! awk -v old_srv="Server = $old_url" -v new_srv="Server = $new_url" '
        /^\[omatube\][[:space:]]*$/ { in_sec = 1; print; next }
        /^\[/ { in_sec = 0; print; next }
        {
            if (in_sec && $0 == old_srv) {
                print new_srv
            } else {
                print
            }
        }
    ' "$conf" > "$tmp"; then
        rm -f "$tmp"
        return 1
    fi

    if cmp -s "$conf" "$tmp"; then
        rm -f "$tmp"
        return 0
    fi

    echo "Migrating [omatube] repository URL in $conf to $new_url..."
    local -a priv=()
    if [[ ! -w $(dirname "$conf") || ! -w $conf ]]; then
        priv=(sudo)
    fi

    local dir_tmp=""
    if ! dir_tmp=$("${priv[@]}" mktemp "${conf}.omatube-tmp.XXXXXX"); then
        rm -f "$tmp"
        return 1
    fi
    if "${priv[@]}" cp -a "$conf" "${conf}.omatube-bak" &&
       "${priv[@]}" tee "$dir_tmp" < "$tmp" >/dev/null &&
       "${priv[@]}" chmod --reference="$conf" "$dir_tmp" &&
       { [[ ${#priv[@]} -eq 0 ]] || "${priv[@]}" chown --reference="$conf" "$dir_tmp"; } &&
       "${priv[@]}" mv -f "$dir_tmp" "$conf"; then
        rm -f "$tmp"
        return 0
    fi
    "${priv[@]}" rm -f "$dir_tmp" 2>/dev/null || true
    rm -f "$tmp"
    return 1
}

if [[ -n ${BASH_SOURCE[0]:-} && ${BASH_SOURCE[0]} != "$0" ]]; then
    return 0
fi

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

if ! grep -qE '^\[omatube\][[:space:]]*$' /etc/pacman.conf; then
    printf '\n[omatube]\nServer = %s\n' "$REPO" | sudo tee -a /etc/pacman.conf >/dev/null
elif [[ $ARCH == aarch64 ]]; then
    migrate_pacman_conf_aarch64 /etc/pacman.conf "$BASE_URL/repo" "$REPO"
fi
sudo pacman -Sy
omarchy pkg add omatube
omatube setup
echo "Omatube is installed and configured. Press Super+Shift+Y with a YouTube URL copied."

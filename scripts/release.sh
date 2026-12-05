#!/usr/bin/env bash
# Release omatube from an already-merged commit on main: verify version, run
# headless tests, tag vX.Y.Z, push the tag, build & GPG-sign the package and
# pacman repo database (GitHub release "repo"), publish the GitHub release, and
# verify the public URLs. Never pushes main directly (main is PR-protected).
#
#   scripts/release.sh [--dry-run] X.Y.Z [NOTES_FILE]
#
# Release notes: NOTES_FILE, else $NOTES (text). A real run with neither dies at
# once; no editor is ever opened (a dry run uses placeholder notes).
#
# --dry-run is side-effect-free: no GPG signing, no passphrase prompt, no
# tagging, pushing, uploading, or publishing. It runs preflight, tests,
# unsigned makepkg + check(), and unsigned repo-add inside /tmp.
set -euo pipefail

REPO=allandehn/omatube
KEY=${OMATUBE_SIGN_KEY:-AC6FF13C76D8916CCCF2DA05C3225162B5257DB4}
DRY=0
[[ ${1:-} == --dry-run ]] && { DRY=1; shift; }
VER=${1:-}; NOTES_FILE=${2:-}

export GIT_EDITOR=false EDITOR=false VISUAL=false GH_PROMPT_DISABLED=1
command -v timeout >/dev/null || { echo "missing tool: timeout (coreutils)" >&2; exit 1; }
SCALE=${OMATUBE_TIMEOUT_SCALE:-1}
STEP=startup
step() { STEP=$*; printf '\n\033[1;36m[%s] ==> %s\033[0m\n' "$(date +%H:%M:%S)" "$*"; }
die()  { printf '\n\033[1;31m[%s] ERROR (step: %s): %s\033[0m\n' "$(date +%H:%M:%S)" "$STEP" "$*" >&2; exit 1; }
trap 'die "failed at line $LINENO: $BASH_COMMAND"' ERR

t() {
  local secs=$(( $1 * SCALE )) rc=0; shift
  timeout -k 10 "$secs" "$@" </dev/null || rc=$?
  if (( rc == 124 || rc == 137 )); then
    die "TIMED OUT after ${secs}s: $*${TIMEOUT_HINT:+ ($TIMEOUT_HINT)}"
  fi
  return $rc
}

# Interactive variant for git commands that may prompt for an SSH passphrase.
t_tty() {
  local secs=$(( $1 * SCALE )) rc=0; shift
  timeout --foreground -k 10 "$secs" "$@" || rc=$?
  if (( rc == 124 || rc == 137 )); then
    die "TIMED OUT after ${secs}s: $*"
  fi
  return $rc
}

# Load the SSH key into ssh-agent once for 2m so git fetch/ls-remote/push do not
# prompt repeatedly. Leaves the terminal attached so ssh-add's prompt is visible.
preload_ssh_key() {
  local ssh_key="$HOME/.ssh/id_ed25519"
  local ssh_pub="$ssh_key.pub"
  local agent_out="" agent_rc=0 key_fp=""

  if ! command -v ssh-add >/dev/null || ! command -v ssh-keygen >/dev/null; then
    echo "ssh-add/ssh-keygen not found; continuing without preloading SSH key."
    return 0
  fi

  agent_out=$(ssh-add -l 2>/dev/null) || agent_rc=$?
  if (( agent_rc != 0 && agent_rc != 1 )); then
    echo "No ssh-agent reachable; continuing without preloading SSH key."
    return 0
  fi

  if [[ ! -f $ssh_key || ! -f $ssh_pub ]]; then
    echo "SSH key $ssh_key not found; continuing without preloading SSH key."
    return 0
  fi

  key_fp=$(ssh-keygen -lf "$ssh_pub" 2>/dev/null | awk '{print $2}') || key_fp=""
  if [[ -n $key_fp ]] && (( agent_rc == 0 )) && grep -Fq -- "$key_fp" <<<"$agent_out"; then
    echo "SSH key $ssh_key already loaded in ssh-agent."
    return 0
  fi

  echo "Loading $ssh_key into ssh-agent for 2m..."
  ssh-add -t 2m "$ssh_key" || die "ssh-add failed for $ssh_key"
}

[[ $VER =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "usage: $0 [--dry-run] X.Y.Z [NOTES_FILE]"
cd "$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
PKG=omatube-$VER-1-any.pkg.tar.zst
WORK=$(mktemp -d /tmp/omatube-rel.XXXX)
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

step "Preflight"
[[ -z $(git status --porcelain) ]] || die "working tree not clean (commit or stash first)"
if (( ! DRY )); then
  [[ $(git branch --show-current) == main ]] || die "not on main"
fi
for cmd in python3 makepkg repo-add curl; do command -v "$cmd" >/dev/null || die "missing tool: $cmd"; done
bash -n install.sh scripts/release.sh || die "shell syntax check failed"
if command -v shellcheck >/dev/null; then shellcheck install.sh scripts/release.sh || die "shellcheck failed"; fi
git rev-parse -q --verify "refs/tags/v$VER" >/dev/null && die "tag v$VER exists locally"

[[ $(/usr/bin/python3 bin/omatube --version) == "omatube $VER" ]] \
  || die "bin/omatube --version is '$(/usr/bin/python3 bin/omatube --version)', expected 'omatube $VER' (bump via PR first)"
grep -qx "pkgver=$VER" packaging/PKGBUILD \
  || die "packaging/PKGBUILD pkgver does not match $VER (bump via PR first)"

if (( ! DRY )); then
  for cmd in gpg gh; do command -v "$cmd" >/dev/null || die "missing tool: $cmd"; done
  t 30 gpg --batch --list-secret-keys "$KEY" >/dev/null 2>&1 || die "signing key $KEY not in gpg"
  echo "Test signature with $KEY (gpg's passphrase dialog may pop up on the desktop)..."
  TIMEOUT_HINT="a gpg passphrase dialog may be waiting on the desktop; enter the passphrase there and rerun"
  t 300 gpg -u "$KEY" --clearsign >/dev/null 2>&1 \
    || die "test signature with $KEY failed (passphrase dialog cancelled or wrong passphrase?)"
  TIMEOUT_HINT=
  preload_ssh_key
  echo "Checking origin/main and remote tags (SSH passphrase prompt may appear)..."
  t_tty 120 git fetch -q origin main
  [[ $(git rev-parse HEAD) == $(git rev-parse origin/main) ]] \
    || die "HEAD does not match origin/main (merge via PR and pull main first)"
  t 60 gh auth status >/dev/null 2>&1 || die "gh is not logged in (run: gh auth login)"
  t_tty 60 git ls-remote --exit-code --tags origin "v$VER" >/dev/null 2>&1 && die "tag v$VER exists on origin"
fi

step "Release notes"
NOTES_OUT=$WORK/notes.md
if [[ -n $NOTES_FILE ]]; then [[ -f $NOTES_FILE ]] || die "notes file not found: $NOTES_FILE"; cp "$NOTES_FILE" "$NOTES_OUT"
elif [[ -n ${NOTES:-} ]]; then printf '%s\n' "$NOTES" > "$NOTES_OUT"
elif (( DRY )); then echo "(dry run notes)" > "$NOTES_OUT"
else die "no release notes: pass NOTES_FILE or set \$NOTES (no editor is opened)"
fi
[[ -s $NOTES_OUT ]] || die "release notes are empty"

step "Headless tests"
t 120 /usr/bin/python3 tests/test_omatube.py -v > "$WORK/test.log" 2>&1 || { cat "$WORK/test.log" >&2; die "headless tests failed"; }

if (( DRY )); then
  step "[dry-run] skip tag and push; archive HEAD instead"
  t 120 git archive --format=tar.gz --prefix="omatube-$VER/" -o "$WORK/omatube-$VER.tar.gz" HEAD
else
  step "Tag v$VER and push tag"
  t 60 git tag -a "v$VER" -m "Omatube $VER"
  t_tty 180 git push -q origin "v$VER"
fi

cp packaging/PKGBUILD packaging/omatube.install "$WORK/"
if (( DRY )); then
  step "[dry-run] Build unsigned package (makepkg)"
  ( cd "$WORK" && t 600 makepkg -f --noconfirm >"$WORK/makepkg.log" 2>&1 ) \
    || { tail -20 "$WORK/makepkg.log" >&2; die "makepkg failed"; }
else
  step "Build and sign the package (makepkg --sign)"
  TIMEOUT_HINT="a gpg passphrase dialog may be waiting on the desktop"
  ( cd "$WORK" && t 600 makepkg --sign --key "$KEY" -f --noconfirm >"$WORK/makepkg.log" 2>&1 ) \
    || { tail -20 "$WORK/makepkg.log" >&2; die "makepkg failed (if gpg asked for a passphrase, unlock the key with: echo | gpg --clearsign -u $KEY >/dev/null, then rerun)"; }
  TIMEOUT_HINT=
fi

mkdir -p "$WORK/r" "$WORK/up"
if (( DRY )); then
  step "[dry-run] Build unsigned repo database"
  cp "$WORK/$PKG" "$WORK/r/"
  ( cd "$WORK/r" && t 300 repo-add -q omatube.db.tar.gz "$PKG" )
  for f in db files; do
    cp "$WORK/r/omatube.$f.tar.gz" "$WORK/up/omatube.$f"
  done
  cp "$WORK/$PKG" "$WORK/up/"
else
  step "Signed repo database"
  cp "$WORK/$PKG" "$WORK/$PKG.sig" "$WORK/r/"
  TIMEOUT_HINT="a gpg passphrase dialog may be waiting on the desktop"
  ( cd "$WORK/r" && t 300 repo-add -q -s -k "$KEY" omatube.db.tar.gz "$PKG" )
  TIMEOUT_HINT=
  for f in db files; do
    cp "$WORK/r/omatube.$f.tar.gz" "$WORK/up/omatube.$f"
    cp "$WORK/r/omatube.$f.tar.gz.sig" "$WORK/up/omatube.$f.sig"
  done
  cp "$WORK/$PKG" "$WORK/$PKG.sig" "$WORK/up/"
  for f in omatube.db omatube.files "$PKG"; do t 30 gpg --batch --verify "$WORK/up/$f.sig" "$WORK/up/$f" 2>/dev/null || die "bad signature on $f"; done
fi

PL=$(tar --zstd -tf "$WORK/$PKG")
for f in usr/bin/omatube usr/bin/omatube-sync usr/share/omatube/youtube-progress-sync.lua usr/share/omatube/config.toml usr/share/licenses/omatube/LICENSE usr/share/doc/omatube/README.md; do
  grep -qx "$f" <<<"$PL" || die "package lacks $f"
done
tar tzf "$WORK/up/omatube.db" | grep -q "^omatube-$VER-1/" || die "repo db does not list omatube-$VER-1"

if (( DRY )); then
  step "[dry-run] would tag v$VER at $(git rev-parse --short HEAD) and upload to release 'repo': $(cd "$WORK/up" && echo *)"
  step "[dry-run] would create release 'Omatube $VER' (latest). Notes:"; cat "$NOTES_OUT"
  step "Dry run OK. Nothing signed, tagged, pushed, or published."
  exit 0
fi

step "Upload to the 'repo' release"
t 60 gh release view repo -R "$REPO" >/dev/null 2>&1 \
  || t 120 gh release create repo -R "$REPO" --title "Package repository" --notes "Signed pacman repo for Omatube." --latest=false
OLD=$(t 60 gh release view repo -R "$REPO" --json assets -q '.assets[].name' | grep -E '^omatube-.*\.pkg\.tar\.zst(\.sig)?$' | grep -v "^$PKG" || true)
t 600 gh release upload repo -R "$REPO" --clobber "$WORK"/up/*
for a in $OLD; do t 60 gh release delete-asset repo "$a" -R "$REPO" -y; done

step "Publish release Omatube $VER"
t 120 gh release create "v$VER" -R "$REPO" --title "Omatube $VER" --notes-file "$NOTES_OUT" --latest --verify-tag

step "Public verification"
sleep 3
TAG=$(curl -fsSL --max-time 60 "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p')
[[ $TAG == "v$VER" ]] || die "latest release is '$TAG', expected v$VER"
curl -fsSL --max-time 120 "https://github.com/$REPO/releases/download/repo/omatube.db" | tar tz | grep -q "^omatube-$VER-1/" \
  || die "public repo db does not list omatube-$VER-1"
for u in "https://raw.githubusercontent.com/$REPO/main/install.sh" "https://github.com/$REPO/releases/download/repo/omatube.db.sig" \
         "https://github.com/allandehn/omaear/releases/download/repo/omaear.asc"; do
  curl -fsIL --max-time 60 -o /dev/null "$u" || die "installer URL not reachable: $u"
done
curl -fsSL --max-time 300 "https://github.com/$REPO/releases/download/repo/$PKG" | tar --zstd -t | grep -qx usr/bin/omatube \
  || die "public package lacks usr/bin/omatube"
step "Released Omatube $VER: https://github.com/$REPO/releases/tag/v$VER"

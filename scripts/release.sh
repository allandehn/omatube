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
# --dry-run does not sign, tag, push, upload, or publish: it runs preflight,
# tests, unsigned makepkg + check(), and unsigned repo-add inside /tmp. The one
# exception, in every mode: if an ssh-agent is reachable and ~/.ssh/id_ed25519
# is not loaded in it, the key is added to that local agent for 10 minutes (see
# load_github_key).
#
# OMATUBE_RELEASE_SSH_KEY overrides the SSH key that load_github_key loads
# (default ~/.ssh/id_ed25519). It is test-only; leave it unset for real runs.
set -euo pipefail

REPO=allandehn/omatube
KEY=${OMATUBE_SIGN_KEY:-AC6FF13C76D8916CCCF2DA05C3225162B5257DB4}

STEP=startup
step() { STEP=$*; printf '\n\033[1;36m[%s] ==> %s\033[0m\n' "$(date +%H:%M:%S)" "$*"; }
die()  { printf '\n\033[1;31m[%s] ERROR (step: %s): %s\033[0m\n' "$(date +%H:%M:%S)" "$STEP" "$*" >&2; exit 1; }

# If an ssh-agent is reachable and ~/.ssh/id_ed25519 is not already loaded,
# add it for 10 minutes. While it is loaded (added now or already there) and
# the caller didn't set GIT_SSH_COMMAND, git uses that agent, because
# ~/.ssh/config may have "IdentityAgent none" for github.com. That config is
# never edited. Runs once at the start of every mode.
#
# The "already loaded" check reads the fingerprint from <key>.pub only.
# ssh-keygen is never run on the private key, which could prompt for its
# passphrase. If <key>.pub is missing or unreadable, the check is skipped and
# ssh-add -t 10m is run anyway (adding a key that is already loaded is fine).
#
# Never fatal: no agent, a missing key, or a failed ssh-add only prints a
# short note (or returns silently if no agent is reachable) and continues.
# ssh-add is not run inside a command substitution so its prompt stays visible.
load_github_key() {
  [[ -n ${SSH_AUTH_SOCK:-} ]] || return 0
  local rc=0
  ssh-add -l </dev/null >/dev/null 2>&1 || rc=$?
  (( rc == 2 )) && return 0

  # OMATUBE_RELEASE_SSH_KEY is for tests only.
  local key=${OMATUBE_RELEASE_SSH_KEY:-$HOME/.ssh/id_ed25519}
  local pub=$key.pub
  if [[ ! -f $key ]]; then
    echo "ssh key not found: $key (skipping ssh-agent load)"
    return 0
  fi
  # .pub only: never ssh-keygen on the private key (could prompt on /dev/tty).
  local want=""
  if [[ -r $pub ]]; then
    want=$(ssh-keygen -lf "$pub" 2>/dev/null | awk 'NR == 1 { print $2 }') || want=""
  fi

  local loaded=0 list=""
  if [[ -n $want ]]; then
    list=$(ssh-add -l </dev/null 2>/dev/null) || true
    if printf '%s\n' "$list" | awk '{ print $2 }' | grep -qxF -- "$want"; then
      loaded=1
    fi
  fi
  if (( loaded )); then
    echo "ssh key $key is already in the ssh-agent"
  else
    echo "Adding $key to the ssh-agent for 10 minutes..."
    rc=0
    ssh-add -t 10m "$key" || rc=$?
    if (( rc != 0 )); then
      echo "ssh-add -t 10m $key failed (exit $rc); continuing without loading it"
      return 0
    fi
  fi
  if [[ -z ${GIT_SSH_COMMAND:-} ]]; then
    export GIT_SSH_COMMAND="ssh -o IdentityAgent=$SSH_AUTH_SOCK"
  fi
}

# Lets tests source this file for load_github_key without running a release.
if [[ ${BASH_SOURCE[0]} != "$0" ]]; then
  return 0
fi

DRY=0
[[ ${1:-} == --dry-run ]] && { DRY=1; shift; }
VER=${1:-}; NOTES_FILE=${2:-}

export GIT_EDITOR=false EDITOR=false VISUAL=false GH_PROMPT_DISABLED=1
command -v timeout >/dev/null || { echo "missing tool: timeout (coreutils)" >&2; exit 1; }
SCALE=${OMATUBE_TIMEOUT_SCALE:-1}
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

[[ $VER =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "usage: $0 [--dry-run] X.Y.Z [NOTES_FILE]"
cd "$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
load_github_key
ARCH=$(uname -m)
PKG=omatube-$VER-1-$ARCH.pkg.tar.zst
WORK=$(mktemp -d /tmp/omatube-rel.XXXX)
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

step "Preflight"
[[ -z $(git status --porcelain) ]] || die "working tree not clean (commit or stash first)"
if (( ! DRY )); then
  [[ $(git branch --show-current) == main ]] || die "not on main"
fi
for cmd in go python3 pacman makepkg repo-add curl; do command -v "$cmd" >/dev/null || die "missing tool: $cmd"; done
pacman -T go >/dev/null 2>&1 || die "install Arch's go package (pacman), makepkg needs it"
bash -n install.sh scripts/release.sh || die "shell syntax check failed"
if command -v shellcheck >/dev/null; then shellcheck install.sh scripts/release.sh || die "shellcheck failed"; fi
git rev-parse -q --verify "refs/tags/v$VER" >/dev/null && die "tag v$VER exists locally"

mkdir -p "$WORK/stage/bin"
ln -s "$(pwd)/share" "$WORK/stage/share"
CGO_ENABLED=0 go build -trimpath -o "$WORK/stage/bin/omatube" ./cmd/omatube || die "go build failed"
BIN_VER=$("$WORK/stage/bin/omatube" --version)
[[ $BIN_VER == "omatube $VER" ]] \
  || die "omatube --version is '$BIN_VER', expected 'omatube $VER' (bump via PR first)"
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
t 120 go test -v ./... > "$WORK/go-test.log" 2>&1 || { cat "$WORK/go-test.log" >&2; die "go tests failed"; }
t 120 env OMATUBE_BIN="$WORK/stage/bin/omatube" /usr/bin/python3 tests/test_omatube.py -v > "$WORK/test.log" 2>&1 || { cat "$WORK/test.log" >&2; die "headless tests failed"; }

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

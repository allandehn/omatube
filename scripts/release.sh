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

# Check whether a tar.gz or tar.zst archive contains an entry matching a grep pattern,
# writing the listing to a temp file so grep's early exit cannot trigger SIGPIPE under pipefail.
archive_contains() {
  local mode=$1 archive=$2 grep_flag=$3 pattern=$4
  local listfile rc=0
  listfile=$(mktemp)
  if [[ $mode == zstd ]]; then
    tar --zstd -tf "$archive" >"$listfile" || rc=$?
  else
    tar -tzf "$archive" >"$listfile" || rc=$?
  fi
  if (( rc == 0 )); then
    grep -q "$grep_flag" -- "$pattern" "$listfile" || rc=$?
  fi
  rm -f "$listfile"
  return "$rc"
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
PKG_X86_64=omatube-$VER-1-x86_64.pkg.tar.zst
PKG_AARCH64=omatube-$VER-1-aarch64.pkg.tar.zst
WORK=$(mktemp -d /tmp/omatube-rel.XXXX)
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

step "Preflight"
[[ -z $(git status --porcelain) ]] || die "working tree not clean (commit or stash first)"
[[ $(uname -m) == x86_64 ]] || die "release.sh must run on x86_64 (builds native x86_64 and cross-compiles aarch64)"
if (( ! DRY )); then
  [[ $(git branch --show-current) == main ]] || die "not on main"
fi
for cmd in go python3 pacman makepkg repo-add curl file; do command -v "$cmd" >/dev/null || die "missing tool: $cmd"; done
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

step "Headless tests (native x86_64)"
t 120 go test -v ./... > "$WORK/go-test.log" 2>&1 || { cat "$WORK/go-test.log" >&2; die "go tests failed"; }
t 120 env OMATUBE_BIN="$WORK/stage/bin/omatube" /usr/bin/python3 tests/test_omatube.py -v > "$WORK/test.log" 2>&1 || { cat "$WORK/test.log" >&2; die "headless tests failed"; }

step "Archive HEAD source tarball (before any tag/push)"
t 120 git archive --format=tar.gz --prefix="omatube-$VER/" -o "$WORK/omatube-$VER.tar.gz" HEAD

build_arch_pkg() {
  local arch=$1
  local bdir="$WORK/build-$arch"
  mkdir -p "$bdir"
  cp packaging/PKGBUILD packaging/omatube.install "$bdir/"
  ln -sf "$WORK/omatube-$VER.tar.gz" "$bdir/omatube-$VER.tar.gz"

  local mflags=(-f --noconfirm)
  if [[ $arch == aarch64 ]]; then
    cat > "$WORK/makepkg-aarch64.conf" <<'EOF'
source /etc/makepkg.conf
CARCH="aarch64"
CHOST="aarch64-unknown-linux-gnu"
OPTIONS+=(!strip !debug)
EOF
    mflags=(--config "$WORK/makepkg-aarch64.conf" --nocheck -f --noconfirm)
  fi
  if (( ! DRY )); then
    mflags+=(--sign --key "$KEY")
    TIMEOUT_HINT="a gpg passphrase dialog may be waiting on the desktop"
  fi
  ( cd "$bdir" && t 600 makepkg "${mflags[@]}" >"$WORK/makepkg-$arch.log" 2>&1 ) \
    || { tail -20 "$WORK/makepkg-$arch.log" >&2; die "makepkg ($arch) failed"; }
  TIMEOUT_HINT=
}

verify_and_stage_repo() {
  local arch=$1 pkg=$2 expected_elf=$3
  local bdir="$WORK/build-$arch"
  local pkg_path="$bdir/$pkg"
  [[ -f $pkg_path ]] || die "missing built package: $pkg_path"

  local pl
  pl=$(tar --zstd -tf "$pkg_path")
  for f in usr/bin/omatube usr/bin/omatube-sync usr/share/omatube/youtube-progress-sync.lua usr/share/omatube/config.toml usr/share/licenses/omatube/LICENSE usr/share/doc/omatube/README.md; do
    grep -qx "$f" <<<"$pl" || die "$pkg lacks $f"
  done

  mkdir -p "$WORK/verify-$arch"
  tar --zstd -xf "$pkg_path" -C "$WORK/verify-$arch" usr/bin/omatube
  local file_desc
  file_desc=$(file "$WORK/verify-$arch/usr/bin/omatube")
  printf '  [%s] %s\n' "$arch" "${file_desc#"$WORK/verify-$arch/"}"
  grep -qF "$expected_elf" <<<"$file_desc" || die "$pkg usr/bin/omatube does not look like $expected_elf: $file_desc"

  local rdir="$WORK/r-$arch"
  local udir="$WORK/up-$arch"
  mkdir -p "$rdir" "$udir"
  cp "$pkg_path" "$rdir/"
  if (( DRY )); then
    ( cd "$rdir" && t 300 repo-add -q omatube.db.tar.gz "$pkg" )
    for f in db files; do
      cp "$rdir/omatube.$f.tar.gz" "$udir/omatube.$f"
    done
    cp "$pkg_path" "$udir/"
  else
    cp "$pkg_path.sig" "$rdir/"
    TIMEOUT_HINT="a gpg passphrase dialog may be waiting on the desktop"
    ( cd "$rdir" && t 300 repo-add -q -s -k "$KEY" omatube.db.tar.gz "$pkg" )
    TIMEOUT_HINT=
    for f in db files; do
      cp "$rdir/omatube.$f.tar.gz" "$udir/omatube.$f"
      cp "$rdir/omatube.$f.tar.gz.sig" "$udir/omatube.$f.sig"
    done
    cp "$pkg_path" "$pkg_path.sig" "$udir/"
    for f in omatube.db omatube.files "$pkg"; do
      t 30 gpg --batch --verify "$udir/$f.sig" "$udir/$f" 2>/dev/null || die "bad signature on $arch/$f"
    done
  fi
  tar tzf "$udir/omatube.db" | grep -q "^omatube-$VER-1/" || die "$arch repo db does not list omatube-$VER-1"
}

if (( DRY )); then
  step "[dry-run] Build unsigned x86_64 package (native + check)"
  build_arch_pkg x86_64
  step "[dry-run] Build unsigned aarch64 package (cross-compiled on x86_64; binary NOT executed/tested here)"
  build_arch_pkg aarch64
  step "[dry-run] Verify binaries and build unsigned repo databases"
else
  step "Build and sign x86_64 package (native + check)"
  build_arch_pkg x86_64
  step "Build and sign aarch64 package (cross-compiled on x86_64; binary NOT executed/tested here)"
  build_arch_pkg aarch64
  step "Verify binaries and build signed repo databases"
fi

verify_and_stage_repo x86_64 "$PKG_X86_64" "x86-64"
verify_and_stage_repo aarch64 "$PKG_AARCH64" "ARM aarch64"

if (( DRY )); then
  HEAD_SHA=$(git rev-parse HEAD)
  SHORT_SHA=$(git rev-parse --short HEAD)
  step "[dry-run] Summary of remote actions for a real $VER release (nothing modified)"
  echo "  Note: x86_64 binary passed native go + Python tests; aarch64 binary was cross-compiled on x86_64 and NOT tested here."
  echo "  Git tag & push: create annotated tag v$VER at $SHORT_SHA and push to origin"
  echo "  Release 'repo' (x86_64 — existing release updated in place):"
  echo "    upload (--clobber): $PKG_X86_64 $PKG_X86_64.sig omatube.db omatube.db.sig omatube.files omatube.files.sig"
  echo "    delete prior omatube-*.pkg.tar.zst(.sig) assets on 'repo' not matching $PKG_X86_64(.sig)"
  echo "  Release 'repo-aarch64' (aarch64 — if absent, creates git tag repo-aarch64 at $SHORT_SHA via --target $HEAD_SHA and GitHub release 'repo-aarch64' with --latest=false):"
  echo "    upload (--clobber): $PKG_AARCH64 $PKG_AARCH64.sig omatube.db omatube.db.sig omatube.files omatube.files.sig"
  echo "    delete prior omatube-*.pkg.tar.zst(.sig) assets on 'repo-aarch64' not matching $PKG_AARCH64(.sig)"
  echo "  GitHub release 'Omatube $VER' (tag v$VER, --latest --verify-tag). Notes:"
  cat "$NOTES_OUT"
  step "Dry run OK. Nothing signed, tagged, pushed, or published."
  exit 0
fi

HEAD_SHA=$(git rev-parse HEAD)
step "Tag v$VER and push tag (after both builds succeeded)"
t 60 git tag -a "v$VER" -m "Omatube $VER"
t_tty 180 git push -q origin "v$VER"

upload_repo_release() {
  local tag=$1 title=$2 notes=$3 pkg=$4 udir=$5
  t 60 gh release view "$tag" -R "$REPO" >/dev/null 2>&1 \
    || t 120 gh release create "$tag" -R "$REPO" --target "$HEAD_SHA" --title "$title" --notes "$notes" --latest=false
  local old
  old=$(t 60 gh release view "$tag" -R "$REPO" --json assets -q '.assets[].name' \
    | grep -E '^omatube-.*\.pkg\.tar\.zst(\.sig)?$' \
    | grep -vxF -e "$pkg" -e "$pkg.sig" || true)
  t 600 gh release upload "$tag" -R "$REPO" --clobber "$udir"/*
  for a in $old; do
    t 60 gh release delete-asset "$tag" "$a" -R "$REPO" -y
  done
}

step "Upload to 'repo' (x86_64) and 'repo-aarch64' (aarch64) releases"
upload_repo_release repo "Package repository" "Signed pacman repo for Omatube (x86_64)." "$PKG_X86_64" "$WORK/up-x86_64"
upload_repo_release repo-aarch64 "Package repository (aarch64)" "Signed pacman repo for Omatube (aarch64)." "$PKG_AARCH64" "$WORK/up-aarch64"

step "Publish release Omatube $VER"
t 120 gh release create "v$VER" -R "$REPO" --title "Omatube $VER" --notes-file "$NOTES_OUT" --latest --verify-tag

step "Public verification"
sleep 3
TAG=$(curl -fsSL --max-time 60 "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p')
[[ $TAG == "v$VER" ]] || die "latest release is '$TAG', expected v$VER"
for spec in "repo:$PKG_X86_64" "repo-aarch64:$PKG_AARCH64"; do
  rtag=${spec%%:*}
  rpkg=${spec#*:}
  local_db="$WORK/verify-$rtag-omatube.db"
  local_pkg="$WORK/verify-$rtag-$rpkg"
  curl -fsSL --max-time 120 "https://github.com/$REPO/releases/download/$rtag/omatube.db" -o "$local_db" \
    || die "failed to download public $rtag db"
  archive_contains gzip "$local_db" -E "^omatube-$VER-1/" \
    || die "public $rtag db does not list omatube-$VER-1"
  curl -fsIL --max-time 60 -o /dev/null "https://github.com/$REPO/releases/download/$rtag/omatube.db.sig" \
    || die "public $rtag db.sig not reachable"
  curl -fsSL --max-time 300 "https://github.com/$REPO/releases/download/$rtag/$rpkg" -o "$local_pkg" \
    || die "failed to download public $rtag package $rpkg"
  archive_contains zstd "$local_pkg" -x "usr/bin/omatube" \
    || die "public $rtag package lacks usr/bin/omatube"
  rm -f "$local_db" "$local_pkg"
done
for u in "https://raw.githubusercontent.com/$REPO/main/install.sh" \
         "https://github.com/allandehn/omaear/releases/download/repo/omaear.asc"; do
  curl -fsIL --max-time 60 -o /dev/null "$u" || die "installer URL not reachable: $u"
done
step "Released Omatube $VER: https://github.com/$REPO/releases/tag/v$VER"

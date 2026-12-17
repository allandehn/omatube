# omatube

A lightweight Arch package for Omarchy that turns `mpv` into a silent, chrome-less Scratchpad YouTube player with local resume and automatic YouTube account progress syncing.

Not affiliated with YouTube, Google, or Omarchy.

## Features

- **Clipboard launch (`Super + Shift + Y`):** Reads a URL from the Wayland clipboard, canonicalizes YouTube links (`youtu.be`, `watch?v=`, `shorts`, `live`, `embed`) and X/Twitter video links (`x.com`, `twitter.com`, `fxtwitter.com`, `vxtwitter.com`, `fixupx.com`, stripping share tracking params), extracts YouTube share timestamps (`?t=34m13s` / `?t=2053` / `#t=...`), pauses any already-playing `omatube` instances, and launches a 16:9 (`1280×720`) floating `mpv` window silently on `special:scratchpad` (cascading each additional open window diagonally so stacked players stay easy to spot).
- **Resume & playback history (`Super + Ctrl + Shift + Y`):** Records recent YouTube and X videos locally in `~/.local/state/mpv/omatube-history.json` (titles — for X, the post text — durations, resume positions, and timestamps). If only one video exists in history, resumes it immediately; if multiple exist, opens Omarchy's native menu (`omarchy-menu-select`, with `walker`/`fzf` fallback) with the most recent video pre-selected so you can hit `Enter` to resume or type to search. Select `Remove from history…` (or run `omatube --history-remove`) to drop specific entries, or `omatube --history-clear` to wipe all entries, without resetting `mpv`'s saved `watch_later` progress. Set `history_limit = 0` to turn history off and hide any existing list (`--resume-last` then falls back to `last-youtube-url`). Use `omatube --history --print` to list history in the terminal.
- **Per-video mono/stereo toggle (`Ctrl + m`):** Toggles mono/stereo inside `mpv` and remembers your choice per video across resumes. Use `omatube --mono` or `omatube --stereo` for a one-off CLI override.
- **Notifications:** Uses a theme-adaptive `omatube-symbolic` icon and shows a transient `Loading video…` toast on keypress that updates in place to `Now playing · 1h 31m` (fresh) or `Now playing` / `Resuming · 12m 48s (1h 18m left)` with an on-the-fly progress hero icon when starting mid-video (clickable to toggle the Scratchpad), plus persistent clickable error toasts pointing to `~/.local/state/mpv/omatube.log` or `~/.local/state/mpv/yt-sync.log`.
- **Local + YouTube progress sync:** Saves local `watch_later` state on quit and syncs the watched position back to your active browser's YouTube account (`browser = "auto"` detects Omarchy's default browser, including Google Chrome, Chromium, Brave, and Firefox) in the background using `yt-dlp`'s cookie decryption.

## Installation (Fresh Omarchy System)

Install the signed `[omatube]` pacman repository (`x86_64` and `aarch64` supported) and configure your user environment (updates then arrive automatically with `omarchy update`):

```bash
curl -fsSL https://raw.githubusercontent.com/allandehn/omatube/main/install.sh | bash
```

If adding `[omatube]` to `/etc/pacman.conf` manually, point `Server` at your architecture's repository database:

- **`x86_64`:**
  ```ini
  [omatube]
  Server = https://github.com/allandehn/omatube/releases/download/repo
  ```
- **`aarch64` (ARM):**
  ```ini
  [omatube]
  Server = https://github.com/allandehn/omatube/releases/download/repo-aarch64
  ```

> **Note for existing `aarch64` users upgrading from `0.2.8` (`-any`) or older:** Update `Server = .../releases/download/repo` in `/etc/pacman.conf` to `Server = .../releases/download/repo-aarch64` (or re-run `install.sh`), then run `sudo pacman -Syu`.

Or build and run setup from a local checkout (requires Go; see [SPEC.md](SPEC.md) for the upcoming Media Console roadmap):

```bash
go build -o bin/omatube ./cmd/omatube
./bin/omatube setup
```

`omatube setup` creates `~/.config/omatube/config.toml` (if missing), symlinks the Lua exit-hook into `~/.config/mpv/scripts/` and `omatube-symbolic.svg` into `~/.local/share/icons/hicolor/scalable/apps/`, and adds marked `omatube` blocks to:
- `~/.config/mpv/mpv.conf` (`save-position-on-quit=yes`, `hwdec=auto-safe`, `watch-later-options-append=audio-channels`)
- `~/.config/mpv/input.conf` (`Ctrl+m` mono/stereo toggle)
- `~/.config/yt-dlp/config` (`--js-runtimes node`)
- `~/.config/hypr/hyprland.lua` (`dk.allandehn.mpv-youtube` Scratchpad rule)
- `~/.config/hypr/bindings.lua` (`SUPER + SHIFT + Y` and `SUPER + CTRL + SHIFT + Y`)

## Configuration (`~/.config/omatube/config.toml`)

- `[playback]` settings (`audio`, `pause_existing`, `notifications`, `use_cookies`, `x_cookies`, `sync_youtube`, `browser`, `keyring`, `player_client`, `history_limit`) take effect immediately on the next launch.
- `x_cookies` defaults to `false` so public X videos play as a guest without sending cookies. Set `x_cookies = true` if you want to play age-gated, NSFW, or login-only X posts (when enabled, your browser's cookies are sent to X via `yt-dlp`).
- Playback history (titles — for X, the post text — positions, and timestamps) is stored locally in `~/.local/state/mpv/omatube-history.json`. Set `history_limit = 0` to disable recording and hide any existing list, or run `omatube --history-clear` to remove saved entries without touching `watch_later`.
- `[window]` and `[bindings]` settings take effect after re-running `omatube setup`.

## Uninstalling

Revert `omatube`'s user-config changes (keeps `~/.config/omatube/config.toml` and local state such as `~/.local/state/mpv/omatube-history.json` and `watch_later/`):

```bash
omatube remove
```

To also remove saved playback history without touching `mpv`'s `watch_later/` resume files, run `omatube --history-clear` (or delete `~/.local/state/mpv/omatube-history.json` and `~/.local/state/mpv/last-youtube-url` directly).

If installed via pacman, remove the package (and optionally remove the `[omatube]` block from `/etc/pacman.conf`):

```bash
sudo pacman -Rns omatube
```

## Troubleshooting

- Playback logs are written to `~/.local/state/mpv/omatube.log`, and YouTube sync logs (without cookies or auth tokens) are written to `~/.local/state/mpv/yt-sync.log`. Error notifications diagnose common causes (stale GNOME Keyring items, missing browser cookies, HTTP 403, sign-in checks, unavailable formats) and open the log on click.
- If you switched browsers (for example from Chromium to Google Chrome on Omarchy 4.6), set `browser = "auto"` (or `"chrome"`) under `[playback]` in `~/.config/omatube/config.toml`.
- If GNOME Keyring reports `Item does not exist!` after deleting or migrating keyring entries, log out and back in to clear `gnome-keyring-daemon`'s stale in-memory item cache.
- If YouTube rejects `yt-dlp`'s default client with `HTTP error 403 Forbidden`, verify cookies are decrypting (`omatube-sync --dry-run ...`) or override `player_client` under `[playback]` in `~/.config/omatube/config.toml` (or one-off with `omatube --player-client <CLIENT> <URL>`; note that unauthenticated clients like `visionos` require `use_cookies = false`). Clear `player_client` back to `""` once `yt-dlp` updates its defaults.
- **Duplicate `Chromium Safe Storage` keyring entries:** Some Electron apps store a GNOME Keyring entry labeled `Chromium Safe Storage` with their own `application` attribute. `omatube-sync` matches the `application` attribute automatically, but `yt-dlp` picks the first matching label — which can silently break cookie decryption for `mpv` playback (causing unauthenticated `403` errors). Inspect and remove stale non-Chromium entries with:
  ```bash
  secret-tool search --all xdg:schema chrome_libsecret_os_crypt_password_v2 2>&1 | grep -E '^label =|^attribute\.application ='
  secret-tool clear xdg:schema chrome_libsecret_os_crypt_password_v2 application <APP_NAME>
  ```
- Verify cookie decryption and player tracking extraction without modifying watch history:
  ```bash
  omatube-sync --dry-run UIcS6PxnDnQ 1800 2053
  ```

## Releasing

`main` is PR-protected: bump the version in `internal/omatube/version.go` and `packaging/PKGBUILD` via a PR first, merge it, pull `main`, then run:

```bash
scripts/release.sh --dry-run X.Y.Z
env NOTES="Release summary." scripts/release.sh X.Y.Z
```

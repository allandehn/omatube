# omatube

A lightweight Arch package for Omarchy that turns `mpv` into a silent, chrome-less Scratchpad YouTube player with local resume and automatic YouTube account progress syncing.

## Features

- **Clipboard launch (`Super + Shift + Y`):** Reads a URL from the Wayland clipboard, canonicalizes YouTube links (`youtu.be`, `watch?v=`, `shorts`, `live`, `embed`), extracts any share timestamp (`?t=34m13s` / `?t=2053` / `#t=...`), pauses any already-playing `omatube` instances, and launches a 16:9 (`1280×720`) floating `mpv` window silently on `special:scratchpad`.
- **Resume last video (`Super + Ctrl + Shift + Y`):** Reopens the last played YouTube video from its saved `mpv` position without reading the clipboard (or notifies if an instance is already open on the Scratchpad).
- **Per-video mono/stereo toggle (`Ctrl + m`):** Toggles mono/stereo inside `mpv` and remembers your choice per video across resumes. Use `omatube --mono` or `omatube --stereo` for a one-off CLI override.
- **Local + YouTube progress sync:** Saves local `watch_later` state on quit and syncs the watched position back to your active Chromium YouTube account in the background using `yt-dlp`'s `GNOMEKEYRING` cookie decryption.

## Installation (Fresh Omarchy System)

Build and install the package with `makepkg`:

```bash
cd packaging
makepkg -si
```

Or install a prebuilt package archive:

```bash
sudo pacman -U packaging/omatube-0.2.1-1-any.pkg.tar.zst
```

Then configure your user environment (idempotent; safe to re-run):

```bash
omatube setup
```

`omatube setup` creates `~/.config/omatube/config.toml` (if missing), symlinks the Lua exit-hook into `~/.config/mpv/scripts/`, and adds marked `omatube` blocks to:
- `~/.config/mpv/mpv.conf` (`save-position-on-quit=yes`, `hwdec=auto-safe`, `watch-later-options-append=audio-channels`)
- `~/.config/mpv/input.conf` (`Ctrl+m` mono/stereo toggle)
- `~/.config/yt-dlp/config` (`--js-runtimes node`)
- `~/.config/hypr/hyprland.lua` (`dk.allandehn.mpv-youtube` Scratchpad rule)
- `~/.config/hypr/bindings.lua` (`SUPER + SHIFT + Y` and `SUPER + CTRL + SHIFT + Y`)

## Configuration (`~/.config/omatube/config.toml`)

- `[playback]` settings (`audio`, `pause_existing`, `use_cookies`, `sync_youtube`, `browser`, `keyring`) take effect immediately on the next launch.
- `[window]` and `[bindings]` settings take effect after re-running `omatube setup`.

To cleanly revert `omatube`'s user-config changes (while keeping your `config.toml`):

```bash
omatube remove
```

## Troubleshooting

- Sync logs (without cookies or auth tokens) are written to `~/.local/state/mpv/yt-sync.log`.
- Verify cookie decryption and player tracking extraction without modifying watch history:
  ```bash
  omatube-sync --dry-run UIcS6PxnDnQ 1800 2053
  ```

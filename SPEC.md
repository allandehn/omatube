# omatube Media Console Specification

## Vision

`omatube` is a lightweight media ingestion and playback console for Omarchy/Arch Linux built around a single Scratchpad `mpv` window. It accepts links from YouTube, YouTube Music, X, and future providers, organizes them into an inbox-style playback queue and playlist folders, automatically prunes finished items while advancing, and syncs watch progress back to the upstream providers.

## Architecture

- **Core engine (Go, stdlib only):** `cmd/omatube` and `internal/omatube` compile into a single native binary (`/usr/bin/omatube`) responsible for configuration loading, URL parsing and canonicalization, queue/history state management, playlist metadata ingestion, `mpv` lifecycle and Unix IPC control, CLI/JSON interfaces, and `setup`/`remove` integration.
- **Provider sync helper (Python):** `bin/omatube-sync` remains an isolated Python helper dedicated to browser SQLite/keyring cookie decryption (Chrome, Chromium, Brave, Firefox) and syncing YouTube watch progress via `yt-dlp`. Keeping it isolated avoids duplicating browser cookie decryption across GNOME Keyring/KWallet in Go.
- **`mpv` Lua hook:** `share/youtube-progress-sync.lua` runs inside the managed `mpv` player (`--script-opts-append=omatube-active=yes`), tracks live playback position/EOF, captures warnings/errors for diagnostic toasts, reports playback progress and completion events, and invokes `omatube-sync`.
- **Console UI (Omarchy Quickshell plugin):** Shipped inside `omatube` and linked into `~/.config/omarchy/plugins/` by `omatube setup` (following the pattern used by `voxtype` and `superwhisper`). Renders as a native theme-adaptive overlay panel backed by fast calls to the `omatube` Go binary; CLI flags remain available as headless/fallback entry points.

## Playback & Queue Model

### Single Scratchpad Window

- All playback targets a single managed Scratchpad `mpv` instance (`app_id = "dk.allandehn.mpv-youtube"`), driven over its Unix IPC socket (`loadfile <url> replace`, `seek`, `audio-channels`, pause/resume, next/prev) rather than stacking separate player windows.
- `mpv` is launched only when no managed instance is currently active.

### 2-Level Nested Active Queue (`omatube-queue.json`)

The active queue (`~/.local/state/mpv/omatube-queue.json`) is strictly two levels deep:

1. **Top-level items:** Individual playable entries (YouTube videos, X video posts/broadcasts) and **Playlist folders** (external playlists/albums from YouTube or YouTube Music, or local user-created folders mixing any supported provider).
2. **Folder tracks:** Ordered child items inside a playlist folder.

### Inbox-Zero Auto-Prune & Autoplay

- Finishing an item (EOF / watched threshold) syncs progress back to the provider (`omatube-sync`) and automatically removes the item from the Active Queue.
- When the last remaining track inside a playlist folder is finished and removed, the playlist folder itself is removed automatically.
- `[playback].autoplay` controls whether playback automatically advances to the next track in the active playlist folder (or the next top-level queue item) on EOF.

### Size-Capped Watched History Archive

- Finished items move out of the Active Queue into a separate searchable history archive (accessible via `/history`), keeping the main queue focused on unfinished items.
- History retention is configured by file size rather than entry count (`[playback].history_max_size`, supporting `KB`, `MB`, `GB` units, or `0` to disable history archiving).
- Age-based pruning commands support cleaning old entries on demand:
  - `/history clear` — clear all archived history (without deleting unfinished `watch_later` resume positions)
  - `/history clear 1w` / `/history clear 7d` / `/history clear 30d` — remove archived entries older than the specified duration (`m`, `h`, `d`, `w`, `mo`, `y`).

## Ingestion & Ambiguous Playlist Handling

### Three Ingest Actions

1. **Play now:** Places the item/playlist at the top of the Queue and switches the single `mpv` window immediately, keeping any previously playing unfinished item right below it in the Queue with its saved resume position.
2. **Play next:** Inserts the item/playlist directly after the currently playing item without interrupting playback.
3. **Queue:** Appends the item/playlist to the end of the Queue without interrupting playback.

### Smart Playlist Prompt

- **Pure video URLs** (`youtu.be/ID`, `watch?v=ID`, `/shorts/ID`, X status/broadcast URLs): ingested immediately with no prompt.
- **Pure playlist URLs** (`youtube.com/playlist?list=...`, `music.youtube.com/playlist?list=...`): ingested as a playlist folder immediately with no prompt.
- **Ambiguous video-in-a-list URLs** (`watch?v=ID&list=...`, covering both explicit `PL...`/`OLAK...` playlists and `RD...` auto-mixes):
  - Configurable via `[playback].playlist_prompt = "ask" | "playlist" | "video"` (default `"ask"`).
  - Under `"ask"`, opens a 1-keypress Quickshell prompt:
    1. **Whole playlist (starting at this video)** (`Enter` default)
    2. **Just this video**
  - Selecting the playlist starts playback on the linked video immediately while a background `yt-dlp --flat-playlist -J` fetch populates the folder's remaining tracks and titles.

## Console Keyboard UX & `/` Command Bar

- **Navigation:** `↑` / `↓` move selection; `Enter` plays an item or opens a playlist folder (`Shift+Enter` plays a folder directly); `→` opens a folder; `←` (or `Esc` / `Backspace` on an empty search box) returns to the parent level with a breadcrumb header (`Queue / <Playlist Name>`).
- **Deletion (`Del`):**
  - On a single track or top-level video: removes immediately without confirmation (retaining unfinished `watch_later` resume state unless explicitly cleared).
  - On a playlist folder: displays an inline confirmation prompt (`Remove "<Name>" (N tracks)? [Enter / Esc]`) before removing.
- **Search & `/` Commands:**
  - Plain text fuzzy-filters items in the current view (Queue, Playlist folder, or `/history`).
  - Prefixing with `/` switches the input bar into a command palette with completions:
    - `/help` — inline reference for commands and shortcuts
    - `/autoplay [on|off]` — toggle or set auto-advance on EOF
    - `/shuffle` / `/loop` — toggle shuffle or repeat for the active playlist
    - `/mono` / `/stereo` — switch audio channels on the live `mpv` window and persist to `config.toml`
    - `/hide` / `/show` (aliases `/audio` / `/video`) — hide the `mpv` window for audio-only playback (`--force-window=no`, `vid=no`) or restore and focus video output (`hide_player` persists across sessions)
    - `/pause` / `/next` / `/prev` — control live playback
    - `/add [url]` / `/next [url]` — ingest URL or clipboard into the current view/folder
    - `/new <name>` — create a local custom playlist folder (can mix YouTube and X links)
    - `/clear` — clear the Active Queue (with confirmation)
    - `/history` — open the Watched History archive view
    - `/history clear [age]` — clear all or age-filtered history entries (e.g. `/history clear 1w`)

## Deferred / Open Decisions

- **Keybinding migration:** Move away from the `Y` keybinding (`SUPER + SHIFT + Y` / `SUPER + CTRL + SHIFT + Y`) to provider-neutral bindings covering console toggle, play-now, and queue-silently once the Quickshell console UX is ready.
- **Install-time binding conflict detection:** Have `omatube setup` inspect existing Hyprland and Omarchy default bindings before writing `~/.config/hypr/bindings.lua`, warn on collisions, and prompt interactively (with a non-interactive flag for automated runs/tests).
- **Auto-hide for music URLs:** Optional automatic `hide_player` enablement for `music.youtube.com` links (`/hide` and `/show` manual toggles with persistent `hide_player` shipped in `v0.3.4`).
- **Hyprland Scratchpad blink investigation:** Investigate the intermittent single-frame border flash reported when an `mpv` window sits hidden on `special:scratchpad` under Hyprland (`0.57.2`, `debug:damage_tracking`, `special` workspace blur, `vo=gpu-next` vs `vo=gpu`).

## Implementation Milestones

- **Milestone 0 — Go Core Port & Specification (v0.3.0):** Port the `bin/omatube` CLI/engine to pure-stdlib Go (`cmd/omatube`, `internal/omatube`) with full test and packaging parity alongside `SPEC.md`.
- **Milestone 1 — Console Engine:** Single-window `mpv` IPC playback controller, 2-level nested `omatube-queue.json`, `yt-dlp --flat-playlist` expansion starting at the target track, Inbox-Zero EOF auto-prune + `autoplay`, Play Now / Play Next / Queue ingest paths, and byte-size-capped Watched History archive with duration filtering.
- **Milestone 2 — Native Quickshell Console UI:** Omarchy Quickshell panel plugin (`omatube setup` symlinked), nested breadcrumb navigation, `Del` handling (immediate for items, inline confirm for folders), `/` command palette + `/help`, and 1-keypress ambiguous playlist prompt.
- **Milestone 3 — Polish & Keybinding Migration:** Local custom folders (`/new`), shuffle/loop state, provider-neutral keybindings with `omatube setup` conflict detection, and optional Omarchy bar Now Playing indicator.

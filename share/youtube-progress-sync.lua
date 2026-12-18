-- Sync YouTube watch position to Chromium's YouTube session on mpv exit/end,
-- and emit in-place "Now playing" / clickable error notifications for omatube.

local utils = require("mp.utils")

local omatube_active = mp.get_opt("omatube-active") == "yes"
local omatube_notify_id = mp.get_opt("omatube-notify_id") or ""
local omatube_log_file = mp.get_opt("omatube-log_file") or ""
local omatube_notifications = mp.get_opt("omatube-notifications") ~= "no"
local omatube_workspace = mp.get_opt("omatube-workspace") or "special:scratchpad"
local omatube_runtime_dir = mp.get_opt("omatube-runtime_dir") or ""
local omatube_started_at = mp.get_opt("omatube-started_at") == "yes"
local omatube_browser = mp.get_opt("omatube-browser") or ""
local omatube_history_url = mp.get_opt("omatube-history_url") or ""
local omatube_history_limit = tonumber(mp.get_opt("omatube-history_limit")) or 50
local omatube_queue_active = mp.get_opt("omatube-queue_active") == "yes"
local omatube_bin = mp.get_opt("omatube-omatube_bin") or ""
local omatube_ipc_socket = mp.get_opt("omatube-ipc_socket") or ""
local omatube_node_id = mp.get_opt("omatube-node_id") or ""
local omatube_track_id = mp.get_opt("omatube-track_id") or ""
local omatube_playlist_pos = mp.get_opt("omatube-playlist_pos") or ""
local initial_file_seen = false
local pending_meta = nil

local state = {
    video_id = nil,
    file_path = nil,
    history_url = nil,
    title = nil,
    node_id = nil,
    track_id = nil,
    playlist_pos = nil,
    started_at = false,
    start_pos = nil,
    last_pos = nil,
    duration = nil,
    synced = false,
    notified_playing = false,
    history_loaded = false,
    history_saved_final = false,
    queue_eof_sent = false,
    log_lines = {},
}

if omatube_active then
    mp.enable_messages("warn")
    mp.register_event("log-message", function(ev)
        if not (ev and ev.text) then
            return
        end
        local line = string.format("[%s] %s", ev.prefix or "", ev.text:gsub("\r?\n$", ""))
        table.insert(state.log_lines, line)
        if #state.log_lines > 64 then
            table.remove(state.log_lines, 1)
        end
    end)
end

local function extract_video_id(path)
    if not path or type(path) ~= "string" then
        return nil
    end
    local lower = path:lower()
    if not (lower:find("youtube%.com") or lower:find("youtu%.be") or lower:find("youtube%-nocookie%.com")) then
        return nil
    end

    local id = path:match("[?&]v=([A-Za-z0-9_-]+)")
        or path:match("youtu%.be/([A-Za-z0-9_-]+)")
        or path:match("/shorts/([A-Za-z0-9_-]+)")
        or path:match("/live/([A-Za-z0-9_-]+)")
        or path:match("/embed/([A-Za-z0-9_-]+)")

    if id and #id == 11 then
        return id
    end
    return nil
end

local function short_path(path)
    local home = os.getenv("HOME")
    if home and home ~= "" and path:sub(1, #home + 1) == home .. "/" then
        return "~/" .. path:sub(#home + 2)
    end
    return path
end

local function is_finite_number(v)
    return type(v) == "number" and v == v and v < math.huge and v > -math.huge
end

local function format_pos(sec)
    sec = math.max(0, math.floor(sec))
    local h = math.floor(sec / 3600)
    local m = math.floor((sec % 3600) / 60)
    local s = sec % 60
    if h > 0 then
        return m > 0 and string.format("%dh %dm", h, m) or string.format("%dh", h)
    end
    if m > 0 then
        return s > 0 and string.format("%dm %ds", m, s) or string.format("%dm", m)
    end
    return string.format("%ds", s)
end

local function format_duration(sec)
    sec = math.max(0, math.floor(sec + 0.5))
    local h = math.floor(sec / 3600)
    local m = math.floor((sec % 3600) / 60)
    local s = sec % 60
    if h > 0 and m > 0 then
        return string.format("%dh %dm", h, m)
    elseif h > 0 then
        return string.format("%dh", h)
    elseif m > 0 then
        return string.format("%dm", m)
    end
    return string.format("%ds", s)
end

local function parse_hex_color(val)
    if type(val) ~= "string" then
        return nil
    end
    local hex = val:match("^%s*(#%x%x%x%x%x%x)%s*$")
    return hex
end

local function read_toml_strings(path)
    local f = io.open(path, "r")
    if not f then
        return {}
    end
    local out = {}
    local section = ""
    for line in f:lines() do
        if not line:match("^%s*#") then
            local sec = line:match("^%s*%[([%w_%-%.]+)%]%s*#?.*$")
            if sec then
                section = sec
            else
                local key, val = line:match('^%s*([%w_%-]+)%s*=%s*"([^"]*)"')
                if not key then
                    key, val = line:match("^%s*([%w_%-]+)%s*=%s*'([^']*)'")
                end
                if key and val then
                    local full = section ~= "" and (section .. "." .. key) or key
                    out[full] = val
                end
            end
        end
    end
    f:close()
    return out
end

local function read_theme_foreground()
    local home = os.getenv("HOME")
    if not home or home == "" then
        return "#cacccc"
    end
    local theme_dir = home .. "/.local/state/omarchy/current/theme"
    local colors = read_toml_strings(theme_dir .. "/colors.toml")
    local shell = read_toml_strings(theme_dir .. "/shell.toml")

    local notif_text = shell["notifications.text"]
    if notif_text then
        local hex = parse_hex_color(notif_text)
        if hex then
            return hex
        end
        local role = notif_text:lower():gsub("^%s+", ""):gsub("%s+$", "")
        local role_hex = parse_hex_color(colors[role])
        if role_hex then
            return role_hex
        end
    end

    return parse_hex_color(colors["foreground"]) or "#cacccc"
end

local function write_progress_hero(ratio)
    local dir = omatube_runtime_dir
    if dir == "" then
        local rt = os.getenv("XDG_RUNTIME_DIR")
        if rt and rt ~= "" then
            dir = rt .. "/mpv-youtube"
        end
    end
    if dir == "" then
        return nil
    end

    local clamped = math.max(0, math.min(1, ratio))
    local fill_w = math.max(4.5, math.min(46.0, 46.0 * clamped))
    local fg = read_theme_foreground()
    local svg = string.format(
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" width="64" height="64">\n'
        .. '  <path d="M32 0.5 A26 26 0 1 0 32 52.5 A26 26 0 1 0 32 0.5 Z M25.5 17.3 Q25.5 15.0 27.5 16.2 L42.2 25.3 Q44.2 26.5 42.2 27.7 L27.5 36.8 Q25.5 38.0 25.5 35.7 Z" fill="%s" fill-rule="evenodd" opacity="0.85"/>\n'
        .. '  <rect x="9" y="59" width="46" height="4.5" rx="2.25" fill="%s" opacity="0.24"/>\n'
        .. '  <rect x="9" y="59" width="%.1f" height="4.5" rx="2.25" fill="%s" opacity="0.92"/>\n'
        .. '</svg>\n',
        fg, fg, fill_w, fg
    )

    local pid = mp.get_property_number("pid") or os.time()
    local path = string.format("%s/hero-%d.svg", dir, pid)
    local f = io.open(path, "w")
    if not f then
        mp.command_native({
            name = "subprocess",
            playback_only = false,
            args = { "mkdir", "-p", dir },
        })
        f = io.open(path, "w")
    end
    if not f then
        return nil
    end
    f:write(svg)
    f:close()
    return path
end

local function send_notification(headline, body, opts)
    opts = opts or {}
    local args = {
        "omarchy-notification-send",
        "--app-name", "omatube",
        "-i", "omatube-symbolic",
        "-u", opts.urgency or "low",
    }
    if opts.image and opts.image ~= "" then
        table.insert(args, "--image")
        table.insert(args, opts.image)
    end
    if opts.transient then
        table.insert(args, "--transient")
    end
    if omatube_notify_id ~= "" then
        table.insert(args, "-r")
        table.insert(args, omatube_notify_id)
    end
    table.insert(args, headline)
    if body and body ~= "" then
        table.insert(args, body)
    end
    if opts.exec_args and #opts.exec_args > 0 then
        table.insert(args, "--exec")
        for _, arg in ipairs(opts.exec_args) do
            table.insert(args, arg)
        end
    end
    mp.command_native({
        name = "subprocess",
        playback_only = false,
        detach = true,
        args = args,
    })
end

local function save_last_youtube_url(video_id)
    local home = os.getenv("HOME")
    if not home or not video_id then
        return
    end
    local dir = home .. "/.local/state/mpv"
    local path = dir .. "/last-youtube-url"
    local f = io.open(path, "w")
    if not f then
        mp.command_native({
            name = "subprocess",
            playback_only = false,
            args = { "mkdir", "-p", dir },
        })
        f = io.open(path, "w")
    end
    if f then
        f:write("https://www.youtube.com/watch?v=" .. video_id .. "\n")
        f:close()
    end
end

local function reset_state()
    state.video_id = nil
    state.file_path = nil
    state.history_url = nil
    state.title = nil
    state.node_id = nil
    state.track_id = nil
    state.playlist_pos = nil
    state.started_at = false
    state.start_pos = nil
    state.last_pos = nil
    state.duration = nil
    state.synced = false
    state.notified_playing = false
    state.history_loaded = false
    state.history_saved_final = false
    state.queue_eof_sent = false
    state.log_lines = {}
end

local function sanitize_title(raw, fallback)
    local s = type(raw) == "string" and raw or ""
    s = s:gsub("\27%][^\7\27]*\27\\", "")
    s = s:gsub("\27%][^\7\27]*\7", "")
    s = s:gsub("\27[PX^_][^\27]*\27\\", "")
    s = s:gsub("\27%[[0-?]*[ -/]*[@-~]", "")
    s = s:gsub("\194\155[0-?]*[ -/]*[@-~]", "")
    s = s:gsub("\27[@-_]", "")
    s = s:gsub("[\9\10\11\12\13]+", " ")
    s = s:gsub("%c+", "")
    s = s:gsub("\194[\128-\159]", "")
    s = s:gsub("  +", " "):gsub("^%s+", ""):gsub("%s+$", "")
    if s == "" then
        return fallback or ""
    end
    return s
end

local function history_source_for(url)
    if url:find("^https://www%.youtube%.com/") then
        return "youtube"
    end
    if url:find("^https://x%.com/") then
        return "x"
    end
    return "other"
end

local function record_history(reason)
    if not omatube_active or omatube_history_limit <= 0 then
        return
    end
    if not state.history_url or state.history_url == "" then
        return
    end
    local home = os.getenv("HOME")
    if not home or home == "" then
        return
    end

    local dir = home .. "/.local/state/mpv"
    local path = dir .. "/omatube-history.json"
    local entries = {}
    local existing = io.open(path, "r")
    if existing then
        local raw = existing:read("*a")
        existing:close()
        if raw and raw ~= "" then
            local parsed = utils.parse_json(raw)
            if type(parsed) == "table" then
                entries = parsed
            end
        end
    end

    local dur = is_finite_number(state.duration) and state.duration > 0 and state.duration or nil
    local pos = is_finite_number(state.last_pos) and math.max(0, state.last_pos) or 0
    local finished = false
    if reason == "eof" and dur then
        pos = dur
        finished = true
    elseif dur and dur > 30 and pos >= (dur - 10) then
        finished = true
    end

    local title = sanitize_title(state.title, state.history_url)

    local updated = {
        {
            url = state.history_url,
            title = title,
            pos = math.floor(pos * 10 + 0.5) / 10,
            duration = dur and (math.floor(dur * 10 + 0.5) / 10) or nil,
            finished = finished,
            played_at = os.time(),
            source = history_source_for(state.history_url),
        },
    }

    for _, item in ipairs(entries) do
        if #updated >= omatube_history_limit then
            break
        end
        if type(item) == "table" and type(item.url) == "string" and item.url ~= "" and item.url ~= state.history_url then
            table.insert(updated, item)
        end
    end

    local encoded = utils.format_json(updated)
    if not encoded then
        return
    end

    local pid = mp.get_property_number("pid") or os.time()
    local tmp_path = string.format("%s/omatube-history.json.%d.tmp", dir, pid)
    local out = io.open(tmp_path, "w")
    if not out then
        mp.command_native({
            name = "subprocess",
            playback_only = false,
            args = { "mkdir", "-p", dir },
        })
        out = io.open(tmp_path, "w")
    end
    if not out then
        return
    end
    out:write(encoded .. "\n")
    out:close()
    os.rename(tmp_path, path)
end

local function sync_progress(reason)
    if state.synced or not state.video_id then
        return
    end

    local end_pos = state.last_pos
    if reason == "eof" and state.duration and state.duration > 1 then
        end_pos = state.duration - 1
    end

    if not end_pos or end_pos < 5 then
        return
    end

    local st = state.start_pos or math.max(0, end_pos - 1)
    if st > end_pos then
        st = math.max(0, end_pos - 1)
    end

    state.synced = true

    mp.command_native({
        name = "subprocess",
        playback_only = false,
        detach = true,
        args = {
            "omatube-sync",
            state.video_id,
            string.format("%.2f", st),
            string.format("%.2f", end_pos),
        },
    })
end

local function dispatch_queue_hook(subcmd)
    if not omatube_queue_active or omatube_bin == "" then
        return false
    end
    local target_url = state.history_url or state.file_path or mp.get_property("path") or ""
    if target_url == "" then
        return false
    end
    local pos = is_finite_number(state.last_pos) and math.max(0, state.last_pos) or 0
    local dur = is_finite_number(state.duration) and state.duration > 0 and state.duration or 0
    local args = {
        omatube_bin,
        subcmd,
        "--url=" .. target_url,
        "--pos=" .. string.format("%.2f", pos),
    }
    if dur > 0 then
        table.insert(args, "--duration=" .. string.format("%.2f", dur))
    end
    if state.node_id and state.node_id ~= "" then
        table.insert(args, "--node-id=" .. state.node_id)
    end
    if state.track_id and state.track_id ~= "" then
        table.insert(args, "--track-id=" .. state.track_id)
    end
    if state.title and state.title ~= "" then
        table.insert(args, "--title=" .. sanitize_title(state.title, target_url))
    end
    if subcmd == "--internal-on-eof" and omatube_ipc_socket ~= "" then
        table.insert(args, "--ipc-socket=" .. omatube_ipc_socket)
    end
    mp.command_native({
        name = "subprocess",
        playback_only = false,
        detach = true,
        args = args,
    })
    return true
end

mp.register_script_message("omatube-load-meta", function(raw_json)
    if not raw_json or raw_json == "" then
        return
    end
    local parsed = utils.parse_json(raw_json)
    if type(parsed) == "table" then
        pending_meta = parsed
    end
end)

mp.register_event("start-file", function()
    reset_state()
    if pending_meta then
        state.node_id = type(pending_meta.node_id) == "string" and pending_meta.node_id or ""
        state.track_id = type(pending_meta.track_id) == "string" and pending_meta.track_id or ""
        state.playlist_pos = type(pending_meta.playlist_pos) == "string" and pending_meta.playlist_pos or ""
        state.started_at = pending_meta.started_at == true
        if type(pending_meta.history_url) == "string" and pending_meta.history_url ~= "" then
            state.history_url = pending_meta.history_url
        end
        if type(pending_meta.title) == "string" and pending_meta.title ~= "" then
            state.title = pending_meta.title
        end
        omatube_notify_id = ""
        pending_meta = nil
    elseif not initial_file_seen then
        state.node_id = omatube_node_id
        state.track_id = omatube_track_id
        state.playlist_pos = omatube_playlist_pos
        state.started_at = omatube_started_at
        if omatube_history_url ~= "" then
            state.history_url = omatube_history_url
        end
    end

    state.file_path = mp.get_property("path")
    state.video_id = extract_video_id(state.file_path)
    if state.video_id then
        save_last_youtube_url(state.video_id)
        state.history_url = "https://www.youtube.com/watch?v=" .. state.video_id
    end
    initial_file_seen = true
end)

mp.register_event("file-loaded", function()
    if not omatube_active then
        return
    end

    local title = mp.get_property("media-title") or mp.get_property("filename") or "Video"
    local pos = mp.get_property_number("time-pos") or mp.get_property_number("playback-time") or 0
    if not is_finite_number(pos) or pos < 0 then
        pos = 0
    end
    local dur = mp.get_property_number("duration") or state.duration
    local has_dur = is_finite_number(dur) and dur > 0

    state.title = title
    state.last_pos = pos
    if has_dur then
        state.duration = dur
    end
    if not state.history_loaded then
        state.history_loaded = true
        if not dispatch_queue_hook("--internal-on-progress") then
            record_history("loaded")
        end
    end

    if not omatube_notifications or state.notified_playing then
        return
    end
    state.notified_playing = true
    local exec_args = nil
    local special_name = omatube_workspace:match("^special:([^%s]+)")
    if special_name then
        exec_args = { "hyprctl", "dispatch", "togglespecialworkspace", special_name }
    end

    local is_mid = (state.started_at and pos >= 1) or (not state.started_at and pos >= 5)
    local pl_badge = (state.playlist_pos and state.playlist_pos ~= "") and (" (" .. state.playlist_pos .. ")") or ""

    local headline = "Now playing" .. pl_badge
    local hero_image = nil
    if is_mid and has_dur then
        local prefix = (state.started_at and "Now playing" or "Resuming") .. pl_badge
        local left = math.max(0, dur - pos)
        headline = string.format("%s · %s (%s left)", prefix, format_pos(pos), format_duration(left))
        hero_image = write_progress_hero(pos / dur)
    elseif is_mid then
        local prefix = (state.started_at and "Now playing" or "Resuming") .. pl_badge
        headline = string.format("%s · %s", prefix, format_pos(pos))
    elseif has_dur then
        headline = string.format("Now playing%s · %s", pl_badge, format_duration(dur))
    end

    send_notification(headline, title, {
        urgency = "low",
        transient = true,
        image = hero_image,
        exec_args = exec_args,
    })
end)

mp.observe_property("time-pos", "number", function(_, val)
    if not val or not is_finite_number(val) then
        return
    end
    if not state.video_id and not state.history_url then
        return
    end
    state.last_pos = val
    if state.video_id and state.start_pos == nil then
        state.start_pos = val
    end
end)

mp.observe_property("duration", "number", function(_, val)
    if val then
        state.duration = val
    end
end)

mp.register_event("seek", function()
    if state.video_id then
        state.start_pos = nil
    end
end)

local function read_log_tail(path, max_bytes)
    if not path or path == "" then
        return ""
    end
    local f = io.open(path, "r")
    if not f then
        return ""
    end
    local size = f:seek("end") or 0
    local start = math.max(0, size - (max_bytes or 16384))
    f:seek("set", start)
    local content = f:read("*a") or ""
    f:close()
    return content
end

local function diagnose_playback_error(log_text, file_error, browser)
    local low = (log_text or ""):lower()
    local browser_label = (browser and browser ~= "") and browser or "your browser"

    if low:find("item does not exist", 1, true) then
        return "Omatube: keyring error",
            "GNOME Keyring returned a stale item — log out and back in to clear it"
    end
    if low:find("could not find", 1, true) and low:find("cookies database", 1, true) then
        return "Omatube: browser cookies not found",
            string.format('No %s cookies found — set browser = "auto" in ~/.config/omatube/config.toml', browser_label)
    end
    if low:find("[twitter]", 1, true) then
        if
            low:find("cookies-from-browser", 1, true)
            or low:find("not authorized", 1, true)
            or low:find("nsfw", 1, true)
            or low:find("age-restricted", 1, true)
            or low:find("login required", 1, true)
            or low:find("must be logged in", 1, true)
        then
            return "Omatube: X sign-in required",
                string.format("Sign in to X in %s and set x_cookies = true in ~/.config/omatube/config.toml", browser_label)
        end
        if low:find("http error 403", 1, true) then
            return "Omatube: X returned 403",
                "Try setting x_cookies = true (or check browser cookies) in ~/.config/omatube/config.toml"
        end
    end
    if low:find("http error 403", 1, true) then
        return "Omatube: YouTube returned 403",
            "Check browser cookies/keyring or set player_client in ~/.config/omatube/config.toml"
    end
    if low:find("sign in to confirm", 1, true) or low:find("please sign in", 1, true) then
        return "Omatube: YouTube sign-in required",
            string.format("Sign in to YouTube in %s or check browser/use_cookies in config.toml", browser_label)
    end
    if low:find("requested format is not available", 1, true) then
        return "Omatube: no playable format",
            "Check player_client and use_cookies in ~/.config/omatube/config.toml"
    end
    if low:find("unsupported url:", 1, true) then
        return "Omatube: unsupported URL",
            "Link isn't a supported video URL"
    end

    local last_ytdl_err = nil
    for line in (log_text or ""):gmatch("[^\r\n]+") do
        local msg = line:match("%[ytdl_hook%]%s+ERROR:%s*(.+)$")
        if msg then
            last_ytdl_err = msg
        end
    end
    if last_ytdl_err then
        last_ytdl_err = last_ytdl_err:gsub("^%[youtube%]%s+[%w_%-]+:%s*", "")
        if #last_ytdl_err > 120 then
            last_ytdl_err = last_ytdl_err:sub(1, 117) .. "…"
        end
        return "Omatube playback failed", last_ytdl_err
    end

    local err = (file_error and file_error ~= "") and file_error or "loading failed"
    return "Omatube playback failed", string.format("Error (%s)", err)
end

mp.register_event("end-file", function(ev)
    local reason = ev and ev.reason or "end"
    if reason == "error" and omatube_active then
        local combined_log = table.concat(state.log_lines, "\n")
        local disk_tail = read_log_tail(omatube_log_file, 16384)
        if disk_tail ~= "" then
            combined_log = combined_log ~= "" and (disk_tail .. "\n" .. combined_log) or disk_tail
        end
        local headline, detail = diagnose_playback_error(combined_log, ev.file_error, omatube_browser)
        local body = (omatube_log_file ~= "")
            and string.format("%s. Check log: %s", detail, short_path(omatube_log_file))
            or detail
        local exec_args = (omatube_log_file ~= "") and { "omarchy-launch-editor", omatube_log_file } or nil
        send_notification(headline, body, {
            urgency = "critical",
            transient = false,
            exec_args = exec_args,
        })
        if omatube_queue_active then
            mp.add_timeout(0.05, function()
                if not mp.get_property("path") and not pending_meta then
                    mp.command("quit 1")
                end
            end)
        end
    end

    if reason == "eof" and omatube_queue_active and omatube_bin ~= "" and not state.queue_eof_sent then
        state.queue_eof_sent = true
        state.history_saved_final = true
        sync_progress("eof")
        dispatch_queue_hook("--internal-on-eof")
        return
    end

    if state.history_loaded and not state.history_saved_final then
        state.history_saved_final = true
        if not dispatch_queue_hook("--internal-on-progress") then
            record_history(reason)
        end
    end
    sync_progress(reason)
end)

mp.register_event("shutdown", function()
    if state.history_loaded and not state.history_saved_final then
        state.history_saved_final = true
        if not dispatch_queue_hook("--internal-on-progress") then
            record_history("quit")
        end
    end
    sync_progress("quit")
end)

-- Sync YouTube watch position to Chromium's YouTube session on mpv exit/end,
-- and emit in-place "Now playing" / clickable error notifications for omatube.

local omatube_active = mp.get_opt("omatube-active") == "yes"
local omatube_notify_id = mp.get_opt("omatube-notify_id") or ""
local omatube_log_file = mp.get_opt("omatube-log_file") or ""
local omatube_notifications = mp.get_opt("omatube-notifications") ~= "no"
local omatube_workspace = mp.get_opt("omatube-workspace") or "special:scratchpad"
local omatube_runtime_dir = mp.get_opt("omatube-runtime_dir") or ""
local omatube_started_at = mp.get_opt("omatube-started_at") == "yes"

local state = {
    video_id = nil,
    start_pos = nil,
    last_pos = nil,
    duration = nil,
    synced = false,
    notified_playing = false,
}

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
    state.start_pos = nil
    state.last_pos = nil
    state.duration = nil
    state.synced = false
    state.notified_playing = false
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

mp.register_event("start-file", function()
    reset_state()
    state.video_id = extract_video_id(mp.get_property("path"))
    if state.video_id then
        save_last_youtube_url(state.video_id)
    end
end)

mp.register_event("file-loaded", function()
    if not (omatube_active and omatube_notifications) or state.notified_playing then
        return
    end
    state.notified_playing = true
    local title = mp.get_property("media-title") or mp.get_property("filename") or "Video"
    local exec_args = nil
    local special_name = omatube_workspace:match("^special:([^%s]+)")
    if special_name then
        exec_args = { "hyprctl", "dispatch", "togglespecialworkspace", special_name }
    end

    local pos = mp.get_property_number("time-pos") or mp.get_property_number("playback-time") or 0
    if not is_finite_number(pos) or pos < 0 then
        pos = 0
    end
    local dur = mp.get_property_number("duration") or state.duration
    local has_dur = is_finite_number(dur) and dur > 0
    local is_mid = (omatube_started_at and pos >= 1) or (not omatube_started_at and pos >= 5)

    local headline = "Now playing"
    local hero_image = nil
    if is_mid and has_dur then
        local prefix = omatube_started_at and "Now playing" or "Resuming"
        local left = math.max(0, dur - pos)
        headline = string.format("%s · %s (%s left)", prefix, format_pos(pos), format_duration(left))
        hero_image = write_progress_hero(pos / dur)
    elseif is_mid then
        local prefix = omatube_started_at and "Now playing" or "Resuming"
        headline = string.format("%s · %s", prefix, format_pos(pos))
    elseif has_dur then
        headline = string.format("Now playing · %s", format_duration(dur))
    end

    send_notification(headline, title, {
        urgency = "low",
        transient = true,
        image = hero_image,
        exec_args = exec_args,
    })
end)

mp.observe_property("time-pos", "number", function(_, val)
    if not state.video_id or not val then
        return
    end
    state.last_pos = val
    if state.start_pos == nil then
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

mp.register_event("end-file", function(ev)
    if ev and ev.reason == "error" and omatube_active then
        local err = (ev.file_error and ev.file_error ~= "") and ev.file_error or "loading failed"
        local body = (omatube_log_file ~= "")
            and string.format("Error (%s). Check log: %s", err, short_path(omatube_log_file))
            or string.format("Error: %s", err)
        local exec_args = (omatube_log_file ~= "") and { "omarchy-launch-editor", omatube_log_file } or nil
        send_notification("Omatube playback failed", body, {
            urgency = "critical",
            transient = false,
            exec_args = exec_args,
        })
    end
    sync_progress(ev and ev.reason or "end")
end)

mp.register_event("shutdown", function()
    sync_progress("quit")
end)

-- Sync YouTube watch position to Chromium's YouTube session on mpv exit/end,
-- and emit in-place "Now playing" / clickable error notifications for omatube.

local omatube_active = mp.get_opt("omatube-active") == "yes"
local omatube_notify_id = mp.get_opt("omatube-notify_id") or ""
local omatube_log_file = mp.get_opt("omatube-log_file") or ""
local omatube_notifications = mp.get_opt("omatube-notifications") ~= "no"
local omatube_workspace = mp.get_opt("omatube-workspace") or "special:scratchpad"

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

local function send_notification(headline, body, opts)
    opts = opts or {}
    local args = {
        "omarchy-notification-send",
        "--app-name", "omatube",
        "-u", opts.urgency or "low",
    }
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
    send_notification("Now playing", title, {
        urgency = "low",
        transient = true,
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

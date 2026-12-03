-- Sync YouTube watch position to Chromium's YouTube session on mpv exit/end.

local state = {
    video_id = nil,
    start_pos = nil,
    last_pos = nil,
    duration = nil,
    synced = false,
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
    sync_progress(ev and ev.reason or "end")
end)

mp.register_event("shutdown", function()
    sync_progress("quit")
end)

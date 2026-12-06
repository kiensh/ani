-- mpv loads command-line scripts before opening the input. The private result
-- contains only numeric ranges and status, never a filename, title or URL.
local mp = require 'mp'
local utils = require 'mp.utils'
local dir = os.getenv('ANI_WATCH_DIR')
if not dir then return end

-- Cocoa normally translates Cmd-W into CLOSE_WIN. When mpv gets the raw key
-- instead, use the same close action (including any user-defined binding).
-- This non-forced fallback never counts playback or writes history by itself.
if mp.get_property_native('platform') == 'darwin' then
    mp.add_key_binding('Meta+w', 'close-window', function() mp.commandv('keypress', 'CLOSE_WIN') end)
end

local loaded, active, ended, invalid, failed = false, false, false, false, false
local duration, last, spans = nil, nil, {}
local function reset() last = nil end
local function finite(x) return x and x == x and x > -math.huge and x < math.huge end
local function count_items(_, n) if n and n > 1 then invalid = true end end
mp.observe_property('playlist-count', 'number', count_items)
mp.register_event('file-loaded', function()
    if loaded then invalid = true end
    loaded, active = true, true
    if mp.get_property_number('playlist-count') ~= 1 then invalid = true end
    reset()
end)
mp.register_event('end-file', function(e)
    if e.reason == 'error' or e.file_error then failed = true end
    -- mpv can redirect a playlist wrapper to a single actual media item.
    if not (e.reason == 'redirect' and not loaded) then
        ended = active and (e.reason == 'eof' or e.reason == 'quit' or e.reason == 'stop')
        if not ended then invalid = true end
    end
    if (e.playlist_insert_num_entries or 0) > 1 then invalid = true end
    active = false
    reset()
end)

for _, event in ipairs({'seek', 'playback-restart'}) do mp.register_event(event, reset) end
for _, prop in ipairs({'pause', 'core-idle', 'paused-for-cache', 'seeking', 'speed'}) do
    mp.observe_property(prop, 'native', reset)
end

mp.add_periodic_timer(0.1, function()
    -- core-idle includes cache starvation and decoder restarts as well as pause.
    if not active or invalid or mp.get_property_native('core-idle') ~= false
       or mp.get_property_native('pause') ~= false or mp.get_property_native('seeking') ~= false
       or mp.get_property_native('paused-for-cache') == true then
        reset()
        return
    end
    local d = mp.get_property_number('duration')
    local pos = mp.get_property_number('time-pos')
    local speed = mp.get_property_number('speed')
    local now = mp.get_time() -- monotonic, not the system clock
    if not finite(d) or d <= 0 or (duration and math.abs(d - duration) > 0.001) then
        invalid = true -- no reliable denominator (e.g. live/sliding timeline)
        return
    end
    duration = duration or d
    if not finite(pos) or not finite(speed) or speed <= 0 or pos < 0 or pos > duration + 0.05 then
        reset()
        return
    end
    pos = math.min(pos, duration)
    if last and pos == last.pos then
        last.stalled = true -- require fresh moving samples on the far side
        return
    end
    if last and not last.stalled and last.speed == speed then
        local dt, advance = now - last.wall, pos - last.pos
        -- Even if an event was coalesced/missed, a long wall gap, rewind, stall
        -- or an implausible leap is a new baseline, never a watched interval.
        -- Allow one frame of timing jitter between the two clock readings.
        if dt > 0 and dt <= 0.5 and advance > 0 and advance <= dt * speed * 1.25 + 0.05 then
            local tail = spans[#spans]
            if tail and tail[2] == last.pos then tail[2] = pos
            elseif #spans < 8192 then spans[#spans + 1] = {last.pos, pos}
            else invalid = true end
        end
    end
    last = {wall = now, pos = pos, speed = speed}
end)

mp.register_event('shutdown', function()
    local f = io.open(utils.join_path(dir, 'result'), 'wb')
    if not f then return end
    f:write(utils.format_json({valid = loaded and ended and not invalid, failed = failed,
                               duration = duration or 0, spans = #spans > 0 and spans or nil}))
    f:close()
end)

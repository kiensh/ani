-- Only the exit position, duration and status go in the private result.
local mp = require 'mp'
local utils = require 'mp.utils'
local dir = os.getenv('ANI_WATCH_DIR')
if not dir then return end

-- Cocoa normally translates Cmd-W into CLOSE_WIN. When mpv gets the raw key
-- instead, use the same close action (including any user-defined binding).
if mp.get_property_native('platform') == 'darwin' then
    mp.add_key_binding('Meta+w', 'close-window', function() mp.commandv('keypress', 'CLOSE_WIN') end)
end

local loaded, active, ended, invalid, failed = false, false, false, false, false
local position, duration
mp.observe_property('playlist-count', 'number', function(_, n)
    if n and n > 1 then invalid = true end
end)
mp.register_event('file-loaded', function()
    if loaded or mp.get_property_number('playlist-count') ~= 1 then invalid = true end
    loaded, active = true, true
end)

-- time-pos and duration are still available during on_unload, but are gone by
-- end-file/shutdown. Read them together, even if the player resumed paused or
-- just sought backward. No timer, high-water mark, or time-played requirement.
mp.add_hook('on_unload', 50, function()
    if active then
        position = mp.get_property_number('time-pos')
        duration = mp.get_property_number('duration')
    end
end)
mp.register_event('end-file', function(e)
    if e.reason == 'error' or e.file_error then failed = true end
    -- A provider wrapper can redirect to one actual media item.
    if not (e.reason == 'redirect' and not loaded) then
        ended = active and (e.reason == 'eof' or e.reason == 'quit' or e.reason == 'stop')
        if not ended then invalid = true end
    end
    if (e.playlist_insert_num_entries or 0) > 1 then invalid = true end
    active = false
end)
mp.register_event('shutdown', function()
    local f = io.open(utils.join_path(dir, 'result'), 'wb')
    if not f then return end
    f:write(utils.format_json({valid = loaded and ended and not invalid, failed = failed,
                               position = position, duration = duration}))
    f:close()
end)

package player

import (
	"context"
	"math"
	"os/exec"
	"testing"
	"time"
)

// Exercise unload and end-file separately: the position disappears before
// end-file, while only end-file can tell us that the close was clean.
func TestObserverExitPosition(t *testing.T) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	for _, tc := range []struct {
		name, events string
		known        bool
		fraction     float64
		failed       bool
	}{
		{"resume paused and immediately quit", `loaded(); props['time-pos']=9.6; close('quit')`, true, .96, false},
		{"close after rewind", `loaded(); props['time-pos']=9.8; props['time-pos']=2; close('stop')`, true, .2, false},
		{"range EOF is not necessarily 100%", `loaded(); props['time-pos']=3; close('eof')`, true, .3, false},
		{"zero", `loaded(); props['time-pos']=0; close('quit')`, true, 0, false},
		{"missing final position", `loaded(); props['time-pos']=nil; close('quit')`, false, 0, false},
		{"unknown duration", `loaded(); props.duration=nil; close('quit')`, false, 0, false},
		{"unloaded without clean end", `loaded(); hooks.on_unload()`, false, 0, false},
		{"error after threshold", `loaded(); props['time-pos']=9.9; close('error')`, false, 0, true},
		{"no file loaded", `close('quit')`, false, 0, false},
		{"single wrapper redirect", `events['end-file']({reason='redirect',playlist_insert_num_entries=1}); loaded(); close('quit')`, true, .95, false},
		{"multiple actual items", `loaded(); close('eof'); loaded(); close('quit')`, false, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := newWatchSession(true)
			if err != nil {
				t.Fatal(err)
			}
			defer s.close()
			fixture := s.path("fixture.lua")
			write(t, fixture, `local real=require 'mp'
local utils=require 'mp.utils'
local props, events, hooks = {['playlist-count']=1},{},{}
package.loaded['mp']={
    observe_property=function() end, register_event=function(k,f) events[k]=f end,
    add_hook=function(k,_,f) hooks[k]=f end,
    get_property_number=function(k) return props[k] end, get_property_native=function(k) return props[k] end
}
dofile(utils.join_path(os.getenv('ANI_WATCH_DIR'), 'watch.lua'))
local function loaded() props.duration=10; props['time-pos']=9.5; events['file-loaded']() end
local function close(reason)
    hooks.on_unload(); props.duration=nil; props['time-pos']=nil
    events['end-file']({reason=reason})
end
`+tc.events+`
events.shutdown(); real.commandv('quit')
`, 0600)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, mpv, "--no-config", "--idle=yes", "--vo=null", "--ao=null", "--script="+fixture)
			cmd.Env = append(cmd.Environ(), "ANI_WATCH_DIR="+s.dir)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v: %s", err, out)
			}
			got, err := s.result()
			if got.Known != tc.known || math.Abs(got.Fraction-tc.fraction) > 1e-8 || (err != nil) != tc.failed {
				t.Fatalf("got %+v, %v; want known=%t, position=%v, failed=%t", got, err, tc.known, tc.fraction, tc.failed)
			}
		})
	}
}

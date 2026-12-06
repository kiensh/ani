package player

import (
	"context"
	"math"
	"os/exec"
	"testing"
	"time"
)

// Replay precisely timed transitions through the bundled observer using mpv's
// own Lua runtime. Particularly useful for stalls and missed samples, which
// cannot be produced reliably by seeking a file on a fast local filesystem.
func TestObserverDiscontinuities(t *testing.T) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	for _, tc := range []struct {
		name, events string
		fraction     float64
		failed       bool
	}{
		{"wall gap", `tick(.1, 0); tick(.2, .1); tick(10, 9.7); tick(10.1, 9.8)`, .02, false},
		{"missing sample", `tick(.1, 0); tick(.2, .1); tick(.3, nil); tick(.4, .4); tick(.5, .5)`, .02, false},
		{"buffering", `tick(.1, 0); tick(.2, .1); props['core-idle']=true; tick(.3, .2); props['core-idle']=false; tick(.4, .3); tick(.5, .4)`, .02, false},
		{"stall", `tick(.1,0); tick(.2,.1); tick(.3,.1); tick(.4,.2); tick(.5,.3)`, .02, false},
		{"seek event", `tick(.1,0); tick(.2,.1); event.seek(); tick(.3,.2); tick(.4,.3)`, .02, false},
		{"coalesced seek", `tick(.1, 0); tick(.2, .1); tick(.3, 9.8); tick(.4, 9.9)`, .02, false},
		{"speed change", `tick(.1, 0); tick(.2, .1); props.speed=2; tick(.3, .3); tick(.4, .5)`, .03, false},
		{"zero duration", `props.duration=0; tick(.1,0); tick(.2,.1)`, 0, false},
		{"unknown duration", `props.duration=nil; tick(.1,0); tick(.2,.1)`, 0, false},
		{"changing duration", `tick(.1,0); tick(.2,.1); props.duration=20; tick(.3,.2)`, 0, false},
		{"wrong end reason", `tick(.1,0); tick(.2,.1); reason='unknown'`, 0, false},
		{"error at eof", `for i=0,95 do tick(i/10,i/10) end; file_error='failed'`, 0, true},
		{"next actual item", `tick(.1,0); tick(.2,.1); event['end-file']({reason='eof'}); event['file-loaded'](); tick(.3,0); tick(.4,.1)`, 0, false},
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
local props={duration=10, speed=1, ['core-idle']=false, pause=false, seeking=false, ['playlist-count']=1}
local event, sample, wall={},nil,0
local fake={
    register_event=function(name, cb) event[name]=cb end, observe_property=function() end,
    add_periodic_timer=function(_, cb) sample=cb end, get_time=function() return wall end,
    get_property_number=function(name) return props[name] end, get_property_native=function(name) return props[name] end
}
package.loaded['mp']=fake
dofile(utils.join_path(os.getenv('ANI_WATCH_DIR'), 'watch.lua'))
local function tick(t,p) wall=t; props['time-pos']=p; sample() end
local reason,file_error='eof',nil
event['file-loaded']()
`+tc.events+`
event['end-file']({reason=reason, file_error=file_error}); event.shutdown()
real.commandv('quit')
`, 0600)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, mpv, "--no-config", "--idle=yes", "--vo=null", "--ao=null", "--script="+fixture)
			cmd.Env = append(cmd.Environ(), "ANI_WATCH_DIR="+s.dir)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v: %s", err, out)
			}
			got, err := s.result()
			if got.Known != (tc.fraction > 0) || math.Abs(got.Fraction-tc.fraction) > 1e-8 || (err != nil) != tc.failed {
				t.Fatalf("got %+v, %v; want coverage %v, failed=%t", got, err, tc.fraction, tc.failed)
			}
		})
	}
}

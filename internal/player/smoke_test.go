package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Exercises the public entry points with a real mpv and locally generated,
// seekable media. No network, user mpv config, audio device or display needed.
func TestLocalPlayback(t *testing.T) {
	if testing.Short() {
		t.Skip("real-time playback")
	}
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	root := t.TempDir()
	clip := filepath.Join(root, "test clip.mkv")
	cmd := exec.Command(ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=64x64:rate=30:duration=5", "-c:v", "ffv1", "-g", "1", clip)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate test clip: %v: %s", err, out)
	}
	tmp := filepath.Join(root, "TMP with ' spaces $")
	if err := os.Mkdir(tmp, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, "scripts"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MPV_HOME", home)
	write(t, filepath.Join(home, "mpv.conf"), "vo=null\nao=null\nterminal=no\nytdl=no\nresume-playback=no\nsave-position-on-quit=no\n", 0600)
	write(t, filepath.Join(home, "scripts", "controls.lua"), smokeControls, 0600)
	for _, tc := range []struct {
		mode     string
		lo, hi   float64
		complete bool
	}{
		{"entire clip", .95, 1, true}, {"stop early", .28, .40, false}, {"jump to credits", .95, 1, true},
		{"rewind", .10, .26, false}, {"pause seek and speed", .91, 1, true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("ANI_TEST_MODE", tc.mode)
			got, err := RunTrackedPlayURL(clip, "generated clip", "", "", mpv, false)
			t.Logf("known=%t exit-position=%.3f complete=%t", got.Known, got.Fraction, got.Completed())
			if err != nil || !got.Known || got.Completed() != tc.complete || got.Fraction < tc.lo || got.Fraction > tc.hi {
				t.Fatalf("got %+v, %v; want %.2f..%.2f", got, err, tc.lo, tc.hi)
			}
		})
	}
	t.Run("playlist", func(t *testing.T) {
		p := filepath.Join(root, "batch.m3u")
		write(t, p, "#EXTM3U\n"+clip+"\n"+clip+"\n", 0600)
		t.Setenv("ANI_TEST_MODE", "playlist")
		got, err := RunTrackedPlayURL(p, "batch", "", "", mpv, false)
		if got.Known || err != nil {
			t.Fatalf("ambiguous: %+v, %v", got, err)
		}
	})
	t.Run("empty file", func(t *testing.T) {
		p := filepath.Join(root, "empty.mkv")
		write(t, p, "", 0600)
		got, err := RunTrackedPlayURL(p, "empty", "", "", mpv, false)
		if got.Known || err == nil {
			t.Fatalf("empty: %+v, %v", got, err)
		}
	})
	t.Run("torrent launcher", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX webtorrent CLI fixture")
		}
		bin := filepath.Join(root, "custom binaries")
		if err := os.Mkdir(bin, 0700); err != nil {
			t.Fatal(err)
		}
		// Match webtorrent-cli: split player-args on spaces; spawn mpv by name;
		// webtorrent is also known to discard its child's nonzero exit status.
		write(t, filepath.Join(bin, "webtorrent"), `#!/bin/sh
[ "$1" = --not-on-top ] && [ "$2" = --mpv ] || exit 8
case "$3" in --player-args=*) options=${3#--player-args=};; *) exit 9;; esac
mpv --really-quiet $options "$ANI_TEST_CLIP"
exit 0
`, 0700)
		// A full custom executable path that webtorrent could not otherwise select.
		customDir := filepath.Join(root, "player with spaces")
		if err := os.Mkdir(customDir, 0700); err != nil {
			t.Fatal(err)
		}
		custom := filepath.Join(customDir, "mpv")
		write(t, custom, `#!/bin/sh
[ -n "$ANI_TEST_EXPECT" ] && [ -f watch.lua ] && exit 15
exec "$ANI_TEST_REAL_MPV" "$@"
`, 0700)
		t.Setenv("ANI_TEST_REAL_MPV", mpv)
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("ANI_TEST_CLIP", clip)
		// Check that the literal title reached mpv, not the CLI shell or Lua source.
		title := ` # "日本語" $(data) 100% '; `
		t.Setenv("ANI_TEST_TITLE", title)
		t.Setenv("ANI_TEST_MODE", "torrent")
		got, err := RunTrackedPlay("magnet:?test", title, custom, false)
		t.Logf("known=%t exit-position=%.3f complete=%t", got.Known, got.Fraction, got.Completed())
		if err != nil || !got.Completed() {
			t.Fatalf("torrent: %+v, %v", got, err)
		}
		t.Setenv("ANI_TEST_CLIP", filepath.Join(root, "empty.mkv"))
		if got, err = RunTrackedPlay("magnet:?test", title, custom, false); err == nil || got.Known {
			t.Fatalf("masked child error: %+v, %v", got, err)
		}
		t.Setenv("ANI_TEST_CLIP", clip)
		t.Setenv("ANI_TEST_EXPECT", "no observer")
		t.Setenv("ANI_TEST_MODE", "stop early")
		if err := RunPlay("magnet:?test", title, custom, false); err != nil {
			t.Fatalf("untracked torrent: %v", err)
		}
	})
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "ani-mpv-") {
			t.Errorf("leaked playback directory: %s", e.Name())
		}
	}
}

const smokeControls = `
local mode = os.getenv('ANI_TEST_MODE')
local stage = 0
mp.add_periodic_timer(0.02, function()
    local p = mp.get_property_number('time-pos')
    if not p then return end
    if mode == 'stop early' and p > 1.45 then mp.commandv('quit')
    elseif mode == 'jump to credits' and stage == 0 and p > 0.8 then
        stage = 1; mp.commandv('seek', 4.25, 'absolute+exact')
    elseif mode == 'rewind' then
        if stage == 0 and p > 0.2 then
            stage = 1; mp.commandv('seek', 4.65, 'absolute+exact')
        elseif stage == 1 and p >= 4.6 then
            stage = 2; mp.commandv('seek', 0.5, 'absolute+exact')
        elseif stage == 2 and p > 0.55 and p < 1.3 then mp.commandv('quit') end
    elseif mode == 'pause seek and speed' then
        if stage == 0 and p > 0.9 then
            stage = 1; mp.set_property_bool('pause', true)
            mp.commandv('seek', 3.45, 'absolute+exact')
            mp.add_timeout(0.5, function()
                mp.set_property_number('speed', 1.5); mp.set_property_bool('pause', false)
            end)
        elseif stage == 1 and p > 4.65 then mp.commandv('quit') end
    elseif mode == 'playlist' and p > 4.8 then mp.commandv('quit')
    elseif mode == 'torrent' and mp.get_property('media-title') ~= os.getenv('ANI_TEST_TITLE') then
        mp.commandv('quit', 11)
    end
end)
`

package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ani/internal/player"
	"ani/internal/trakt"
)

type playbackAccount struct {
	connected bool
	writes    int
	title     trakt.Title
	episode   *trakt.Episode
	outcome   trakt.Completion
	err       error
}

func (a *playbackAccount) Connected() bool { return a.connected }
func (a *playbackAccount) CompletePlayback(_ context.Context, title trakt.Title, episode *trakt.Episode) (trakt.Completion, error) {
	a.writes++
	a.title, a.episode = title, episode
	return a.outcome, a.err
}

func TestMoviePlaybackWriteGate(t *testing.T) {
	movie := trakt.Title{Kind: "movie", ID: 12}
	show := trakt.Title{Kind: "series", ID: 17}
	ep := &trakt.Episode{Season: 2, Number: 3, ID: 71}
	full := player.WatchResult{Known: true, Fraction: 1}
	for _, tc := range []struct {
		name                                         string
		title                                        trakt.Title
		ep                                           *trakt.Episode
		watch                                        player.WatchResult
		readOnly, dry, signedOut, disconnect, failed bool
		wantMeasure, wantWrite                       bool
	}{
		{name: "exact threshold", title: movie, watch: player.WatchResult{Known: true, Fraction: .90}, wantMeasure: true, wantWrite: true},
		{name: "exact episode", title: show, ep: ep, watch: full, wantMeasure: true, wantWrite: true},
		{name: "just below", title: movie, watch: player.WatchResult{Known: true, Fraction: .8999}, wantMeasure: true},
		{name: "missing telemetry", title: movie, watch: player.WatchResult{Fraction: 1}, wantMeasure: true},
		{name: "player error overrides exit position", title: movie, watch: full, failed: true, wantMeasure: true},
		{name: "disabled", title: movie, watch: full, readOnly: true},
		{name: "dry run", title: movie, watch: full, dry: true},
		{name: "signed out", title: movie, watch: full, signedOut: true},
		{name: "disconnected while playing", title: movie, watch: full, disconnect: true, wantMeasure: true},
		{name: "series without episode", title: show, watch: full},
		{name: "no episode ID", title: show, ep: &trakt.Episode{Season: 2, Number: 3}, watch: full},
		{name: "episode supplied for movie", title: movie, ep: ep, watch: full},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &playbackAccount{connected: !tc.signedOut, outcome: trakt.Completion{HistoryConfirmed: true}}
			opt := &Options{DryRun: tc.dry, AutoTrack: !tc.readOnly}
			prompts := 0
			confirm := func(title trakt.Title, episode *trakt.Episode, percent int) (bool, error) {
				prompts++
				if title.ID != tc.title.ID || title.Kind != tc.title.Kind || episode != tc.ep || percent != int(tc.watch.Fraction*100) || a.writes != 0 {
					t.Fatalf("unexpected confirmation for %+v, %+v at %d%% (prior writes=%d)", title, episode, percent, a.writes)
				}
				return true, nil
			}
			r, err := playAndTrackMovie(t.Context(), opt, a, tc.title, tc.ep, confirm, func(measure bool) (player.WatchResult, error) {
				if measure != tc.wantMeasure {
					t.Fatalf("measure=%v, want %v", measure, tc.wantMeasure)
				}
				if tc.disconnect {
					a.connected = false
				}
				if tc.failed {
					return tc.watch, errors.New("player failed")
				}
				return tc.watch, nil
			})
			if (err != nil) != tc.failed || r.HistoryConfirmed != tc.wantWrite || a.writes > 1 || (a.writes == 1) != tc.wantWrite || prompts != a.writes {
				t.Fatalf("prompts=%d writes=%d result=%+v err=%v", prompts, a.writes, r, err)
			}
			if tc.wantWrite && (a.title.Kind != tc.title.Kind || a.title.ID != tc.title.ID || a.episode != tc.ep) {
				t.Fatalf("wrong target: %+v %+v", a.title, a.episode)
			}
		})
	}
}

func TestPlaybackDoesNotWriteWithoutConfirmation(t *testing.T) {
	promptErr := errors.New("terminal closed")
	for _, tc := range []struct {
		name            string
		yes, disconnect bool
		err             error
	}{
		{name: "No or Esc"},
		{name: "dialog failed", yes: true, err: promptErr},
		{name: "signed out while deciding", yes: true, disconnect: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &playbackAccount{connected: true}
			prompts := 0
			confirm := func(trakt.Title, *trakt.Episode, int) (bool, error) {
				prompts++
				if tc.disconnect {
					a.connected = false
				}
				return tc.yes, tc.err
			}
			r, err := playAndTrackMovie(t.Context(), &Options{AutoTrack: true}, a, trakt.Title{Kind: "movie", ID: 12}, nil, confirm, func(bool) (player.WatchResult, error) { return player.WatchResult{Known: true, Fraction: .95}, nil })
			if !errors.Is(err, tc.err) || prompts != 1 || a.writes != 0 || r.HistoryConfirmed || r.WriteUncertain || r.Next != nil || (err == nil && r.Notice == "") {
				t.Fatalf("prompts=%d writes=%d result=%+v err=%v", prompts, a.writes, r, err)
			}
		})
	}
}

func TestPlaybackPreservesPartialTraktResult(t *testing.T) {
	cause := errors.New("cleanup response lost")
	a := &playbackAccount{connected: true, outcome: trakt.Completion{HistoryConfirmed: true, WriteUncertain: true}, err: cause}
	confirm := func(trakt.Title, *trakt.Episode, int) (bool, error) { return true, nil }
	r, err := playAndTrackMovie(t.Context(), &Options{AutoTrack: true}, a, trakt.Title{Kind: "movie", ID: 12}, nil, confirm, func(bool) (player.WatchResult, error) { return player.WatchResult{Known: true, Fraction: .95}, nil })
	if !errors.Is(err, cause) || a.writes != 1 || !r.HistoryConfirmed || !r.WriteUncertain || strings.Contains(r.Notice, "Removed") {
		t.Fatalf("writes=%d result=%+v err=%v", a.writes, r, err)
	}
}

// Drive the app's write decision with actual mpv telemetry, not an injected
// percentage. The account is in-memory; neither run can touch an online history.
func TestLocalMpvToAccount(t *testing.T) {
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
	dir := t.TempDir()
	clip := filepath.Join(dir, "clip.mkv")
	if out, err := exec.Command(ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=64x64:rate=30:duration=6", "-c:v", "ffv1", "-g", "1", clip).CombinedOutput(); err != nil {
		t.Fatalf("generate clip: %v: %s", err, out)
	}
	t.Setenv("MPV_HOME", dir)
	const cfg = "vo=null\nao=null\nterminal=no\nytdl=no\nresume-playback=no\nsave-position-on-quit=no\n"
	movie := trakt.Title{Kind: "movie", ID: 12, Name: "Fixture"}
	// Cocoa normally translates Cmd-W in the video window to CLOSE_WIN. Also
	// exercise the raw Meta+w key when the native menu doesn't consume it.
	// Inject the key in this mpv only, never into the user's foreground window.
	scripts := filepath.Join(dir, "scripts")
	if err := os.Mkdir(scripts, 0700); err != nil {
		t.Fatal(err)
	}
	const closeDriver = `local key = os.getenv('ANI_TEST_CLOSE_KEY')
if not key or key == '' then return end
local sent = false
mp.add_periodic_timer(0.05, function()
    local paused = mp.get_property_bool('pause') and not mp.get_property_bool('seeking') and mp.get_property_number('time-pos')
    if not sent and (mp.get_property_bool('eof-reached') or paused) then
        sent = true
        mp.commandv('keypress', key)
        mp.add_timeout(1, function() mp.commandv('quit', 9) end) -- unhandled key
    end
end)
mp.add_timeout(15, function() mp.commandv('quit', 10) end) -- EOF never reached
`
	if err := os.WriteFile(filepath.Join(scripts, "close-driver.lua"), []byte(closeDriver), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, config, key   string
		wantWrites          int
		seedResume, decline bool
	}{
		{name: "only credits", config: "start=90%\n", wantWrites: 1},
		{name: "full playback", wantWrites: 1},
		{name: "native window close", config: "keep-open=yes\n", key: "CLOSE_WIN", wantWrites: 1},
		{name: "raw Cmd-W", config: "keep-open=yes\nmacos-menu-shortcuts=no\n", key: "Meta+w", wantWrites: 1},
		{name: "raw Cmd-W at credits while paused", config: "pause=yes\nmacos-menu-shortcuts=no\nstart=95%\n", key: "Meta+w", wantWrites: 1},
		{name: "close below threshold while paused", config: "pause=yes\nstart=80%\n", key: "CLOSE_WIN"},
		{name: "reopen saved position and confirm", config: "pause=yes\nresume-playback=yes\nwatch-later-dir=~~/watch_later\n", key: "CLOSE_WIN", seedResume: true, wantWrites: 1},
		{name: "reopen saved position and decline", config: "pause=yes\nresume-playback=yes\nwatch-later-dir=~~/watch_later\n", key: "CLOSE_WIN", seedResume: true, decline: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.key == "Meta+w" && runtime.GOOS != "darwin" {
				t.Skip("macOS Command-W fallback")
			}
			t.Setenv("ANI_TEST_CLOSE_KEY", tc.key)
			if err := os.WriteFile(filepath.Join(dir, "mpv.conf"), []byte(cfg+tc.config), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.seedResume {
				// A separate, untracked mpv process leaves a real watch-later entry in
				// MPV_HOME. The tracked reopen has no --start and plays zero seconds.
				cmd := exec.CommandContext(t.Context(), mpv, "--start=95%", "--save-position-on-quit=yes", "--", clip)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("seed mpv resume position: %v: %s", err, out)
				}
			}
			a := &playbackAccount{connected: true, outcome: trakt.Completion{HistoryConfirmed: true, Removed: true}}
			prompts := 0
			confirm := func(title trakt.Title, ep *trakt.Episode, percent int) (bool, error) {
				prompts++
				if a.writes != 0 || percent < 90 || title.ID != movie.ID || ep != nil {
					t.Fatalf("unexpected prompt for %+v, %+v at %d%% (prior writes=%d)", title, ep, percent, a.writes)
				}
				return !tc.decline, nil
			}
			r, err := playAndTrackMovie(t.Context(), &Options{AutoTrack: true}, a, movie, nil, confirm, func(measure bool) (player.WatchResult, error) {
				if !measure {
					t.Fatal("observer disabled")
				}
				return player.RunTrackedPlayURL(clip, movie.Name, "", "", mpv, false)
			})
			if err != nil || prompts > 1 || (prompts == 1) != (tc.wantWrites == 1 || tc.decline) || a.writes != tc.wantWrites || r.HistoryConfirmed != (tc.wantWrites == 1) || (a.writes == 1 && (a.title.ID != movie.ID || a.episode != nil)) {
				t.Fatalf("prompts=%d writes=%d result=%+v err=%v", prompts, a.writes, r, err)
			}
		})
	}
}

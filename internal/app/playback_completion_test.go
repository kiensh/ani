package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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
		{name: "player error overrides coverage", title: movie, watch: full, failed: true, wantMeasure: true},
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
			r, err := playAndTrackMovie(t.Context(), opt, a, tc.title, tc.ep, func(measure bool) (player.WatchResult, error) {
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
			if (err != nil) != tc.failed || r.HistoryConfirmed != tc.wantWrite || a.writes > 1 || (a.writes == 1) != tc.wantWrite {
				t.Fatalf("writes=%d result=%+v err=%v", a.writes, r, err)
			}
			if tc.wantWrite && (a.title.Kind != tc.title.Kind || a.title.ID != tc.title.ID || a.episode != tc.ep) {
				t.Fatalf("wrong target: %+v %+v", a.title, a.episode)
			}
		})
	}
}

func TestPlaybackPreservesPartialTraktResult(t *testing.T) {
	cause := errors.New("cleanup response lost")
	a := &playbackAccount{connected: true, outcome: trakt.Completion{HistoryConfirmed: true, WriteUncertain: true}, err: cause}
	r, err := playAndTrackMovie(t.Context(), &Options{AutoTrack: true}, a, trakt.Title{Kind: "movie", ID: 12}, nil, func(bool) (player.WatchResult, error) { return player.WatchResult{Known: true, Fraction: .95}, nil })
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
	for _, tc := range []struct {
		name, config string
		wantWrites   int
	}{{"only credits", "start=90%\n", 0}, {"full playback", "", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, "mpv.conf"), []byte(cfg+tc.config), 0600); err != nil {
				t.Fatal(err)
			}
			a := &playbackAccount{connected: true, outcome: trakt.Completion{HistoryConfirmed: true, Removed: true}}
			r, err := playAndTrackMovie(t.Context(), &Options{AutoTrack: true}, a, movie, nil, func(measure bool) (player.WatchResult, error) {
				if !measure {
					t.Fatal("observer disabled")
				}
				return player.RunTrackedPlayURL(clip, movie.Name, "", "", mpv, false)
			})
			if err != nil || a.writes != tc.wantWrites || r.HistoryConfirmed != (tc.wantWrites == 1) || (a.writes == 1 && (a.title.ID != movie.ID || a.episode != nil)) {
				t.Fatalf("writes=%d result=%+v err=%v", a.writes, r, err)
			}
		})
	}
}

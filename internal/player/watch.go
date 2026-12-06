package player

import (
	_ "embed"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
)

// WatchResult is the final playhead position of one successfully loaded item.
// Unknown is distinct from closing at the beginning (a known zero).
type WatchResult struct {
	Known    bool
	Fraction float64 // exit position / duration, in [0, 1]
}

func (r WatchResult) Completed() bool { return r.Known && r.Fraction >= 0.90 }

//go:embed watch.lua
var observer []byte

// A new private directory per invocation makes the result available even for
// very short files or a player launched much later by webtorrent. No polling,
// persistent playback history, media identifiers or socket listeners.
type watchSession struct{ dir string }

func newWatchSession(tracked bool) (*watchSession, error) {
	// Use an absolute temp path: webtorrent runs in the private directory.
	base, err := filepath.Abs(os.TempDir())
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(base, "ani-mpv-*")
	if err != nil {
		return nil, err
	}
	s := &watchSession{dir}
	if tracked {
		if err := os.WriteFile(s.path("watch.lua"), observer, 0600); err != nil {
			s.close()
			return nil, err
		}
		// Lua's io.open has no permissions argument. Create the file privately
		// first; if the observer never writes it, an empty result is unknown.
		if err := os.WriteFile(s.path("result"), nil, 0600); err != nil {
			s.close()
			return nil, err
		}
	}
	return s, nil
}

func (s *watchSession) path(name string) string { return filepath.Join(s.dir, name) }
func (s *watchSession) close()                  { _ = os.RemoveAll(s.dir) }

func (s *watchSession) result() (WatchResult, error) {
	data, err := os.ReadFile(s.path("result"))
	if err != nil {
		return WatchResult{}, nil // no Lua support, script disabled, unclean shutdown, etc.
	}
	var report struct {
		Valid    bool
		Failed   bool
		Duration float64
		Position *float64 // a missing position is not the same as closing at zero
	}
	if json.Unmarshal(data, &report) != nil {
		return WatchResult{}, nil
	}
	if report.Failed {
		return WatchResult{}, errors.New("mpv reported a playback error")
	}
	if !report.Valid || report.Duration <= 0 || report.Position == nil {
		return WatchResult{}, nil
	}
	pos := *report.Position
	if pos < 0 || pos > report.Duration+0.05 { // allow final-frame timestamp rounding
		return WatchResult{}, nil
	}
	return WatchResult{Known: true, Fraction: math.Min(pos/report.Duration, 1)}, nil
}

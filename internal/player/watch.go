package player

import (
	_ "embed"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
)

// WatchResult measures only this playback of one item, not a resume position.
// Unknown is deliberately distinct from watching the whole item (or none of it).
type WatchResult struct {
	Known    bool
	Fraction float64 // union of observed played intervals / duration, in [0, 1]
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
		Spans    [][]float64
	}
	if json.Unmarshal(data, &report) != nil {
		return WatchResult{}, nil
	}
	if report.Failed {
		return WatchResult{}, errors.New("mpv reported a playback error")
	}
	if !report.Valid || report.Duration <= 0 || len(report.Spans) == 0 {
		return WatchResult{}, nil
	}
	// Linear playback is one span. Sort only after playback and union overlaps
	// so rewinding and rewatching the same material never earns extra credit.
	for _, p := range report.Spans {
		if len(p) != 2 || p[0] < 0 || p[1] <= p[0] || p[1] > report.Duration {
			return WatchResult{}, nil
		}
	}
	sort.Slice(report.Spans, func(i, j int) bool { return report.Spans[i][0] < report.Spans[j][0] })
	var end, total float64
	for _, p := range report.Spans {
		if p[1] > end {
			total += p[1] - max(end, p[0])
			end = p[1]
		}
	}
	return WatchResult{true, math.Min(total/report.Duration, 1)}, nil
}

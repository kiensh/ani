package tui

import (
	"context"
	"fmt"
	"time"

	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
)

// Status is evidence for the current authorization, not navigation state. A
// nil shelf is unknown; a non-nil empty set is a *successful complete* read.
// A recent history page, a different shelf, or playback proves no negatives.
type movieStatus struct {
	watchlist, watched map[previewID]bool
	history            map[previewID]movieHistoryStatus
	listRetry          time.Time
	expires            time.Time
	confirmed          *movieTrackForm // the one fact established by a successful write
}

type movieHistoryStatus struct {
	watched  bool               // movie play history
	progress trakt.ShowProgress // series / individual episodes
	retry    time.Time          // a failed read is unknown; don't hammer it on every focus
}

func (h movieHistoryStatus) retryDue() bool {
	return !h.retry.IsZero() && time.Now().After(h.retry)
}

func readSeriesStatus(ctx context.Context, a MovieAccount, title trakt.Title) movieHistoryStatus {
	p, err := a.WatchedProgress(ctx, title)
	if err != nil {
		return movieHistoryStatus{retry: time.Now().Add(statusBackoff)}
	}
	return movieHistoryStatus{progress: p}
}

func (s *movieStatus) rememberHistory(k previewID, h movieHistoryStatus) {
	if s.history == nil {
		s.history = make(map[previewID]movieHistoryStatus)
	}
	s.history[k] = h
}

func (m *moviePicker) resetStatus() {
	m.stopPreview() // cancel work and reject late replies, even for the same ID
	m.status = movieStatus{}
}

func statusSet(rows []trakt.Title) map[previewID]bool {
	set := make(map[previewID]bool, len(rows))
	for _, t := range rows {
		set[previewKey(t)] = true
	}
	return set
}

func (s *movieStatus) listed(t trakt.Title) (bool, bool) {
	if s.watchlist != nil {
		return s.watchlist[previewKey(t)], true
	}
	f := s.confirmed
	if f != nil && f.watchlist && previewKey(f.title) == previewKey(t) {
		return true, true
	}
	return false, false
}

func (s *movieStatus) movieWatched(t trakt.Title) (bool, bool) {
	k := previewKey(t)
	if s.watched != nil {
		return s.watched[k], true
	}
	if h, ok := s.history[k]; ok && h.retry.IsZero() {
		return h.watched, true
	}
	if f := s.confirmed; f != nil && !f.watchlist && f.episode == nil && previewKey(f.title) == k {
		return true, true
	}
	return false, false
}

type movieWatchlistStatusMsg struct {
	generation int
	ids        map[previewID]bool
	err        error
}

type movieHistoryStatusMsg struct {
	generation int
	key        previewID
	status     movieHistoryStatus
	err        error
}

const statusBackoff = 30 * time.Second

// A long session can see edits made on another device. Expire the whole small
// in-memory snapshot on the next interaction, not on a background poll.
func (m *moviePicker) expireStatus() {
	if !m.connected {
		return
	}
	now := time.Now()
	if !m.status.expires.IsZero() && !now.Before(m.status.expires) {
		m.resetStatus()
	}
	if m.status.expires.IsZero() {
		m.status.expires = now.Add(5 * time.Minute)
	}
}

// Called only by the focus debounce (never View). A series gets one progress
// response for all its episodes; a movie gets a one-item history check unless
// the complete Watched Movies shelf already answered. No playback provider,
// writes, extra title resolution, or prompting for optional login here.
func (m *moviePicker) statusCmd(t trakt.Title) tea.Cmd {
	a := m.account
	if !m.connected || a == nil {
		return nil
	}
	ctx, generation := m.preview.ctx, m.preview.generation
	s, k := &m.status, previewKey(t)
	var list, history tea.Cmd
	if _, ok := s.listed(t); !ok && time.Now().After(s.listRetry) && !(m.view == movieWatchlist && m.cancel != nil) {
		list = func() tea.Msg {
			rows, err := a.Watchlist(ctx)
			msg := movieWatchlistStatusMsg{generation: generation, err: err}
			if err == nil {
				msg.ids = statusSet(rows)
			}
			return msg
		}
	}
	h, cached := s.history[k]
	if !cached || h.retryDue() {
		switch t.Kind {
		case "movie":
			if _, ok := s.movieWatched(t); !ok && !(m.view == movieWatched && m.cancel != nil) {
				history = func() tea.Msg {
					seen, err := a.IsWatched(ctx, t, 0, 0)
					return movieHistoryStatusMsg{generation, k, movieHistoryStatus{watched: seen}, err}
				}
			}
		case "series":
			history = func() tea.Msg {
				return movieHistoryStatusMsg{generation, k, readSeriesStatus(ctx, a, t), nil}
			}
		}
	}
	return tea.Batch(list, history)
}

func statusYesNo(yes, known, checking bool) string {
	switch {
	case known && yes:
		return "yes"
	case known:
		return "no"
	case checking:
		return "checking…"
	default:
		return "unknown"
	}
}

// Both answers have explicit scope, even with no artwork, failed reads, or a
// series watchlist entry open on one of its episodes.
func (m *moviePicker) statusLines(t trakt.Title) []string {
	if !m.connected {
		return []string{"Trakt: signed out"}
	}
	if t.ID <= 0 || (t.Kind != "movie" && t.Kind != "series") {
		return []string{"Trakt status: unknown"}
	}
	s, k := &m.status, previewKey(t)
	checking := m.preview.focus.title == k && m.preview.cancel != nil
	listed, listKnown := s.listed(t)
	list := "My Watchlist: " + statusYesNo(listed, listKnown, checking && s.listRetry.IsZero())
	h, ok := s.history[k]
	if t.Kind == "movie" {
		seen, known := s.movieWatched(t)
		return []string{"Watched: " + statusYesNo(seen, known, checking && !ok), list}
	}
	list = "Series · " + list
	known := ok && h.retry.IsZero()
	if m.stage == movieEpisodes && m.rowCount() > 0 {
		e := m.episodes()[m.cursor[movieEpisodes]]
		seen, recorded := h.progress.Episodes[[2]int{e.Season, e.Number}]
		if f := s.confirmed; !recorded && f != nil && f.episode != nil && previewKey(f.title) == previewKey(t) && f.episode.ID == e.ID && f.episode.Season == e.Season && f.episode.Number == e.Number {
			seen, recorded = true, true
		}
		return []string{fmt.Sprintf("S%02dE%02d watched: %s", e.Season, e.Number, statusYesNo(seen, recorded, checking && !ok)), list}
	}
	if known {
		return []string{fmt.Sprintf("Series: %d watched · %d aired", h.progress.Completed, h.progress.Aired), list}
	}
	if checking && !ok {
		return []string{"Series progress: checking…", list}
	}
	return []string{"Series progress: unknown", list}
}

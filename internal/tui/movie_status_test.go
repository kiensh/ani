package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"ani/internal/mal"
	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
)

type statusAccount struct {
	movieAccountStub
	history                 map[int]bool
	progress                trakt.ShowProgress
	err                     error
	movieReads, seriesReads []int
}

func (a *statusAccount) IsWatched(_ context.Context, t trakt.Title, season, episode int) (bool, error) {
	if t.Kind != "movie" || t.ID <= 0 || season != 0 || episode != 0 {
		panic("movie status must use the exact movie ID")
	}
	a.movieReads = append(a.movieReads, t.ID)
	return a.history[t.ID], a.err
}
func (a *statusAccount) WatchedProgress(_ context.Context, t trakt.Title) (trakt.ShowProgress, error) {
	if t.Kind != "series" || t.ID <= 0 {
		panic("episode progress must use the exact series ID")
	}
	a.seriesReads = append(a.seriesReads, t.ID)
	return a.progress, a.err
}

func statusPicker(t *testing.T, a *statusAccount, titles ...trakt.Title) *moviePicker {
	t.Helper()
	m := newMoviePicker("", &movieFixture{}, a, nil, nil)
	m.dialog = movieAccountDialog{}
	m.stage, m.view, m.titles = movieTitles, movieResults, titles
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 25})
	t.Cleanup(m.stopPreview)
	t.Cleanup(m.stopLoad)
	return m
}

// Deliver only the deferred read commands; never sleep, use network, or start a
// terminal. Fixtures can deliver old responses even after their context canceled.
func applyStatusCmd(t *testing.T, m *moviePicker, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			applyStatusCmd(t, m, c)
		}
	case movieWatchlistStatusMsg, movieHistoryStatusMsg:
		m.Update(msg)
	default:
		t.Fatalf("unexpected command result %T", msg)
	}
}
func settleStatus(t *testing.T, m *moviePicker) {
	t.Helper()
	_, cmd := m.Update(moviePreviewDue(m.preview.generation))
	applyStatusCmd(t, m, cmd)
}
func expectStatus(t *testing.T, m *moviePicker, wants ...string) {
	t.Helper()
	// Use the same short content budget as a compact command pane. Long names
	// and posters must not displace either account answer.
	l := moviePaneLayout{detailW: 38, detailH: 3}
	v := fitPaneHeight(m.previewText(l), l.detailH)
	for _, w := range wants {
		if !strings.Contains(v, w) {
			t.Fatalf("missing %q in preview:\n%s", w, v)
		}
	}
}

func TestPreviewMovieHistoryAndWatchlistAreIndependent(t *testing.T) {
	listed := trakt.Title{Kind: "movie", ID: 7, Name: "Title with the same name"}
	seen := listed
	seen.ID = 9
	show := listed
	show.Kind = "series" // different namespace, same numeric ID
	a := &statusAccount{movieAccountStub: movieAccountStub{connected: true, shelf: []trakt.Title{listed}}, history: map[int]bool{9: true}}
	m := statusPicker(t, a, listed, seen, show)
	// Rapid changes skip the first title. Opening/filtering the command list
	// doesn't cancel the new preview or cause a read by rendering it.
	old := m.preview.generation
	oldCtx := m.preview.ctx
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if _, cmd := m.Update(moviePreviewDue(old)); cmd != nil || oldCtx.Err() == nil {
		t.Fatal("stale focus survived")
	}
	m.Update(movieKey(":"))
	m.Update(movieKey("watched"))
	for range 3 {
		_ = m.View()
	}
	if m.preview.cancel == nil || a.shelfCalls != 0 || len(a.movieReads) != 0 {
		t.Fatal("rendering or palette opened a request")
	}
	settleStatus(t, m)
	expectStatus(t, m, "Watched: yes", "My Watchlist: no")
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	settleStatus(t, m)
	expectStatus(t, m, "Watched: no", "My Watchlist: yes")
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	settleStatus(t, m)
	if a.shelfCalls != 1 || len(a.movieReads) != 2 || a.movieReads[0] != 9 || a.movieReads[1] != 7 {
		t.Fatalf("uncached or wrong history target: %+v", a)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	expectStatus(t, m, "Series · My Watchlist: no")
}

func TestPreviewUsesOnlyCompleteShelfEvidence(t *testing.T) {
	one := trakt.Title{Kind: "movie", ID: 1, Name: "One"}
	two := trakt.Title{Kind: "movie", ID: 2, Name: "Two"}
	a := &statusAccount{movieAccountStub: movieAccountStub{connected: true, shelf: []trakt.Title{two}, films: []trakt.Title{one}}}
	m := statusPicker(t, a, one, two)
	finishMovieLoad(t, m, m.showView(movieWatched))
	expectStatus(t, m, "Watched: yes", "My Watchlist: checking")
	finishMovieLoad(t, m, m.showView(movieWatchlist))
	expectStatus(t, m, "Watched: no", "My Watchlist: yes")
	settleStatus(t, m)
	if len(a.movieReads) != 0 || a.filmsCalls != 1 || a.shelfCalls != 1 {
		t.Fatal("re-read known facts")
	}
	// Leave the authorization while keeping this exact shelf row as a
	// navigation address. It doesn't establish the possibly new user's state.
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	a.shelf = nil
	back := newMoviePicker("", &movieFixture{}, a, nil, m.MovieState)
	t.Cleanup(back.stopPreview)
	back.Update(tea.WindowSizeMsg{Width: 100, Height: 25})
	expectStatus(t, back, "Watched: checking", "My Watchlist: checking")
	settleStatus(t, back)
	expectStatus(t, back, "Watched: no", "My Watchlist: no")
}

func TestPreviewMovieCanBeBothWatchedAndOnWatchlist(t *testing.T) {
	item := trakt.Title{Kind: "movie", ID: 11, Name: "A previously seen movie"}
	a := &statusAccount{movieAccountStub: movieAccountStub{trackerStub: &trackerStub{}, connected: true}, history: map[int]bool{11: true}}
	m := statusPicker(t, a, item)
	settleStatus(t, m)
	expectStatus(t, m, "Watched: yes", "My Watchlist: no")
	m.Update(movieKey("w"))
	_, save := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	finishMovieLoad(t, m, save)
	expectStatus(t, m, "Watched: checking", "My Watchlist: yes")
	settleStatus(t, m)
	expectStatus(t, m, "Watched: yes", "My Watchlist: yes")
	if len(a.movieReads) != 2 || a.shelfCalls != 1 || a.watchlist != 1 || a.watched != 0 {
		t.Fatalf("did not separate confirmed watchlist write from history evidence: %+v", a)
	}
	// Same picker, still connected, but possibly a different account after
	// playback or reauthorization. Re-read rather than resurrect old evidence.
	a.history[11] = false
	m.resumeAccount()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 25})
	settleStatus(t, m)
	expectStatus(t, m, "Watched: no", "My Watchlist: no")
}

func TestPreviewScopesEpisodeProgressAndConfirmedWrites(t *testing.T) {
	show := trakt.Title{Kind: "series", ID: 17, Name: "A long series name that would normally wrap over two lines"}
	a := &statusAccount{movieAccountStub: movieAccountStub{trackerStub: &trackerStub{}, connected: true, shelf: []trakt.Title{show}}, progress: trakt.ShowProgress{
		Completed: 1, Aired: 5, Episodes: map[[2]int]bool{{1, 1}: true, {1, 2}: false},
	}}
	m := statusPicker(t, a, show)
	settleStatus(t, m)
	expectStatus(t, m, "Series: 1 watched · 5 aired", "Series · My Watchlist: yes")
	m.stage, m.seasons = movieEpisodes, []int{1}
	m.bySeason = map[int][]trakt.Episode{1: {{ID: 11, Season: 1, Number: 1}, {ID: 12, Season: 1, Number: 2}, {ID: 13, Season: 1, Number: 3}}}
	expectStatus(t, m, "S01E01 watched: yes", "Series · My Watchlist: yes")
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	expectStatus(t, m, "S01E02 watched: no")
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	expectStatus(t, m, "S01E03 watched: unknown") // omitted episode isn't unwatched
	settleStatus(t, m)
	if len(a.seriesReads) != 1 || a.seriesReads[0] != 17 || len(a.movieReads) != 0 {
		t.Fatal("moving through episodes made another account read")
	}
	m.Update(movieKey("m"))
	_, save := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	finishMovieLoad(t, m, save)
	expectStatus(t, m, "S01E03 watched: yes", "Series · My Watchlist: checking")
	// Only the confirmed episode is known; no arithmetic or whole-show watched.
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	expectStatus(t, m, "S01E02 watched: checking")
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	expectStatus(t, m, "Series progress: checking")
	a.shelf = nil // Trakt may remove a series from the watchlist on a play
	a.progress.Completed = 2
	settleStatus(t, m)
	expectStatus(t, m, "Series: 2 watched · 5 aired", "Series · My Watchlist: no")
}

func TestPreviewUnknownFailuresCancelExpiryAndAccountChange(t *testing.T) {
	one := trakt.Title{Kind: "movie", ID: 1, Name: "A"}
	two := one
	two.ID = 2
	a := &statusAccount{movieAccountStub: movieAccountStub{connected: true, shelfErr: context.DeadlineExceeded}, history: map[int]bool{1: true}, err: errors.New("offline")}
	m := statusPicker(t, a, one, two)
	id := m.preview.generation
	_, late := m.Update(moviePreviewDue(id))
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	applyStatusCmd(t, m, late) // don't trust a late result, even if it wasn't canceled by this fake
	expectStatus(t, m, "Watched: checking", "My Watchlist: checking")
	settleStatus(t, m)
	expectStatus(t, m, "Watched: unknown", "My Watchlist: unknown")
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	settleStatus(t, m)
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	settleStatus(t, m)
	if a.shelfCalls != 2 || len(a.movieReads) != 3 {
		t.Fatalf("failed reads retried on each focus: %+v", a)
	}
	a.err, a.shelfErr = nil, nil
	a.history[2] = true
	m.status.expires = time.Now().Add(-1 * time.Second)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 25})
	settleStatus(t, m)
	expectStatus(t, m, "Watched: yes", "My Watchlist: no")
	old := m.preview.generation
	a.connected = false
	m.resumeAccount()
	m.Update(movieHistoryStatusMsg{generation: old, key: previewKey(two), status: movieHistoryStatus{watched: true}})
	expectStatus(t, m, "Trakt: signed out")
	if m.status.watched != nil || len(m.status.history) != 0 {
		t.Fatal("restored status from prior authorization")
	}
	calls := a.shelfCalls + len(a.movieReads)
	for range 3 {
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 25})
		settleStatus(t, m)
		_ = m.View()
	}
	if a.shelfCalls+len(a.movieReads) != calls {
		t.Fatal("signed-out preview read private status")
	}
}

func TestPreviewMALListStatusFromExistingData(t *testing.T) {
	item := mal.Item{MalID: 42, Title: "Example", ListStatus: "on_hold", WatchedEps: 3, TotalEps: 14}
	m := newSeriesViewPicker([]mal.Item{item}, &RelatedSource{})
	for _, tc := range []struct {
		status      string
		watched, id int
		thin        bool
		want        string
	}{
		{"on_hold", 3, 42, false, "On Hold"}, {"completed", 14, 42, false, "Completed"},
		{"", 0, 42, false, "Not in My List"}, {"", 4, 42, false, "unknown"},
		{"", 0, 42, true, "unknown"}, {"", 0, 0, false, "unknown"},
	} {
		m.view[0].ListStatus, m.view[0].WatchedEps, m.view[0].MalID, m.seriesView = tc.status, tc.watched, tc.id, tc.thin
		got := m.renderMetadata()
		if !strings.Contains(got, "MAL:") || !strings.Contains(got, tc.want) {
			t.Fatalf("%+v: %s", tc, got)
		}
	}
}

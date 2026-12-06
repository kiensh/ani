package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
)

type movieFixture struct {
	titles, recent           []trakt.Title
	recentCalls, searchCalls int
	eps                      []trakt.Episode
	err                      error
	lastQuery                string
	seriesID                 int
}

func (f *movieFixture) RecentReleases(context.Context) ([]trakt.Title, error) {
	f.recentCalls++
	return f.recent, f.err
}
func (f *movieFixture) SearchTitles(_ context.Context, q string) ([]trakt.Title, error) {
	f.searchCalls++
	f.lastQuery = q
	return f.titles, f.err
}
func (f *movieFixture) Episodes(_ context.Context, t trakt.Title) ([]trakt.Episode, error) {
	f.seriesID = t.ID
	return f.eps, f.err
}

func TestMoviePickerNavigation(t *testing.T) {
	f := &movieFixture{titles: []trakt.Title{{Name: "Test", Kind: "movie", Year: 2010, ID: 101}, {Name: "Test", Kind: "series", Year: 2025, ID: 202}}, eps: []trakt.Episode{{Season: 3, Number: 2, Name: "Other", ID: 32}, {Season: 1, Number: 2, Name: "Second", ID: 12}, {Season: 3, Number: 1, Name: "First", ID: 31}}}
	m := &moviePicker{MovieState: &MovieState{}, catalog: f, width: 80, height: 22}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("사과 Pie")})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(cmd())
	if m.stage != movieTitles || f.lastQuery != "사과 Pie" || !strings.Contains(m.View(), "[series] Test (2025)") {
		t.Fatalf("title search: %s", m.View())
	}
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.play || cmd == nil || f.seriesID != 0 {
		t.Fatal("movie should play immediately without requesting episodes")
	}
	m.play = false
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(cmd())
	if f.seriesID != 202 || f.searchCalls != 1 || m.stage != movieSeasons || m.seasons[0] != 1 || m.seasons[1] != 3 {
		t.Fatalf("seasons: %s", m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.stage != movieEpisodes || m.episodes()[m.cursor[movieEpisodes]].Name != "Other" || !strings.Contains(m.View(), "S03E02") {
		t.Fatalf("episodes: %s", m.View())
	}
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.play || cmd == nil {
		t.Fatal("expected selected episode to play")
	}
	m.play = false
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.stage != movieSeasons || m.cursor[movieSeasons] != 1 {
		t.Fatal("lost season on back")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.stage != movieTitles || m.cursor[movieTitles] != 1 {
		t.Fatal("lost series on back")
	}
}

func TestMoviePlaybackNoWriteRestoresRowAndDropsOldStatus(t *testing.T) {
	for _, tc := range []struct {
		name, notice string
		err          error
	}{
		{"incomplete", "Stopped before completion; no history update.", nil},
		{"manual", "Manual tracking: press m to mark watched.", nil},
		{"dry run", "Dry run: no changes made.", nil},
		{"failed player", "", errors.New("player failed")},
		{"no evidence", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pick := trakt.Title{ID: 2, Kind: "movie", Name: "Selected"}
			a := &movieAccountStub{trackerStub: &trackerStub{}, connected: true, shelf: []trakt.Title{{ID: 1, Kind: "movie", Name: "First"}, pick}}
			m := newMoviePicker("", &movieFixture{}, a, nil, nil)
			m.width, m.height = 100, 24
			finishMovieLoad(t, m, m.Init())
			m.Update(tea.KeyMsg{Type: tea.KeyDown})
			stale := movieWatchlistStatusMsg{generation: m.preview.generation, ids: statusSet(a.shelf)}
			m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			m.afterPlayback(MoviePlaybackResult{Notice: tc.notice}, tc.err)
			m.Update(stale) // a delayed response from before leaving for playback
			if m.play || m.view != movieWatchlist || m.titles[m.cursor[movieTitles]] != pick || m.Init() != nil || a.shelfCalls != 1 {
				t.Fatal("no-write outcome changed the shelf, cursor or playback state")
			}
			if m.status.watchlist != nil || m.preview.cancel != nil || a.watched+a.watchlist+len(a.episodes) != 0 {
				t.Fatal("old status or a new history write on resume")
			}
			if m.notice != tc.notice || !strings.Contains(m.View(), tc.notice) || strings.Contains(m.View(), "Finished watching?") || tc.err != nil && !strings.Contains(m.View(), tc.err.Error()) {
				t.Fatalf("wrong outcome feedback: %s", m.View())
			}
		})
	}
}

func TestMoviePlaybackRefreshKeepsPartialFeedback(t *testing.T) {
	pick := trakt.Title{Kind: "movie", ID: 15, Name: "Selected"}
	for _, tc := range []struct {
		name   string
		result MoviePlaybackResult
		err    error
	}{
		{"confirmed", MoviePlaybackResult{Notice: "History synced; watchlist entry removed.", HistoryConfirmed: true}, nil},
		{"partial", MoviePlaybackResult{Notice: "History synced.", HistoryConfirmed: true}, errors.New("watchlist cleanup failed")},
		{"uncertain", MoviePlaybackResult{WriteUncertain: true}, errors.New("history update not confirmed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &movieAccountStub{trackerStub: &trackerStub{}, connected: true, shelf: []trakt.Title{pick}}
			m := newMoviePicker("", &movieFixture{}, a, nil, nil)
			finishMovieLoad(t, m, m.Init())
			m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			m.afterPlayback(tc.result, tc.err)
			a.shelf = nil // only the server's readback can establish removal
			refresh := m.Init()
			if m.status.watchlist != nil || len(m.titles) != 0 || !m.shelfStale || refresh == nil {
				t.Fatal("kept stale watchlist evidence or failed to schedule a reload")
			}
			finishMovieLoad(t, m, refresh)
			if m.shelfStale || m.view != movieWatchlist || m.cursor[movieTitles] != 0 || len(m.titles) != 0 || a.shelfCalls != 2 || a.watched+a.watchlist != 0 {
				t.Fatal("did not read back current membership exactly once")
			}
			if !strings.Contains(m.View(), tc.result.Notice) || tc.err != nil && !strings.Contains(m.View(), tc.err.Error()) {
				t.Fatalf("shelf refresh hid the playback outcome: %s", m.View())
			}
		})
	}
}

func TestMovieSearchCancelRetryAndEmpty(t *testing.T) {
	f := &movieFixture{err: errors.New("catalog unavailable")}
	m := &moviePicker{MovieState: &MovieState{initial: true, query: []rune("Test")}, catalog: f}
	first := m.Init()
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(first())
	if m.cancel != nil || m.problem != "" || m.stage != movieSearch {
		t.Fatal("late cancelled response changed picker")
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(cmd())
	if !strings.Contains(m.View(), "catalog unavailable") {
		t.Fatal("error hidden")
	}
	f.err = nil
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(cmd())
	if !strings.Contains(m.View(), "No matching") {
		t.Fatal("missing no-results message")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil || len(m.query) != 0 {
		t.Fatal("blank search should make no request")
	}
}

func TestMovieCatalogAccessibleFromLatestUploads(t *testing.T) {
	for _, via := range []string{"Tab", "palette"} {
		t.Run(via, func(t *testing.T) {
			m := newReleasePicker(nil, "", "", "newest", nil, true, nil, nil, nil, 0, false)
			m.provider = "torrent"
			m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
			key := tabMsg()
			if via == "palette" {
				m.Update(keyMsg(':')) // the initial fetch has not even returned yet
				for _, r := range "source movies" {
					m.Update(keyMsg(r))
				}
				if !strings.Contains(m.View(), "Movies & TV") {
					t.Fatal("Movies & TV source not visible on the logged-out landing page")
				}
				key = enterMsg()
			}
			_, cmd := m.Update(key)
			if cmd == nil || *m.result != (Result{MediaSwitch: MediaMovies}) || m.provider != "torrent" {
				t.Fatalf("expected only a media switch, got %+v (provider %q)", *m.result, m.provider)
			}
		})
	}
}

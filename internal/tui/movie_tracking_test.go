package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
)

type trackerStub struct {
	writeErr               error
	completion             *trakt.Completion
	id, watchlist, watched int
	episodes               []trakt.Episode
}

func (s *trackerStub) AddWatchlist(_ context.Context, t trakt.Title) error {
	s.id = t.ID
	s.watchlist++
	return s.writeErr
}
func (s *trackerStub) CompletePlayback(_ context.Context, t trakt.Title, e *trakt.Episode) (trakt.Completion, error) {
	s.id = t.ID
	switch {
	case t.Kind == "movie" && e == nil:
		s.watched++
	case t.Kind == "series" && e != nil:
		s.episodes = append(s.episodes, *e)
	default:
		panic("expected a movie or a specific episode of the selected show")
	}
	if s.completion != nil {
		return *s.completion, s.writeErr
	}
	return trakt.Completion{HistoryConfirmed: s.writeErr == nil}, s.writeErr
}
func movieKey(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func trackingPicker(s *trackerStub, title trakt.Title) *moviePicker {
	a := &movieAccountStub{trackerStub: s, connected: true}
	m := newMoviePicker("", &movieFixture{}, a, nil, nil)
	m.stage, m.view, m.titles = movieTitles, movieRecent, []trakt.Title{title}
	m.width, m.height = 80, 20
	return m
}

func TestTraktConfirmExactEpisode(t *testing.T) {
	s := &trackerStub{}
	m := trackingPicker(s, trakt.Title{Name: "Dig", Year: 2026, Kind: "series", ID: 4})
	for _, stage := range []movieStage{movieTitles, movieSeasons} {
		m.stage, m.seasons = stage, []int{2}
		m.Update(movieKey("m"))
		if m.track != nil || !strings.Contains(m.problem, "Select an episode") {
			t.Fatal("whole-series or season mark was allowed")
		}
	}
	m.stage = movieEpisodes
	ep := trakt.Episode{Season: 2, Number: 7, Name: "Focus", ID: 907}
	m.bySeason = map[int][]trakt.Episode{2: {ep}}
	_, cmd := m.Update(movieKey("m"))
	view := m.View()
	if cmd != nil || !strings.Contains(view, "S02E07") || !strings.Contains(view, "Trakt #907") || !strings.Contains(view, "Enter confirm") {
		t.Fatalf("expected a local confirmation for the selected episode: %s", view)
	}
	_, write := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	_, again := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if again != nil {
		t.Fatal("double submit while saving")
	}
	finishMovieLoad(t, m, write)
	if len(s.episodes) != 1 || s.episodes[0] != ep || s.watched != 0 || s.watchlist != 0 || m.track != nil || !strings.Contains(m.View(), "marked watched") {
		t.Fatalf("bad confirmation: %+v %s", s, m.View())
	}
}

func TestMovieManualCompletionKeepsHistoryOnCleanupFailure(t *testing.T) {
	first := trakt.Episode{ID: 10, Season: 1, Number: 1}
	next := trakt.Episode{ID: 20, Season: 2, Number: 1}
	s := &trackerStub{writeErr: errors.New("cleanup failed"), completion: &trakt.Completion{HistoryConfirmed: true, Next: &next}}
	m := trackingPicker(s, trakt.Title{ID: 42, Name: "Show", Kind: "series"})
	m.view, m.stage, m.seasons = movieInProgress, movieEpisodes, []int{1, 2}
	m.bySeason = map[int][]trakt.Episode{1: {first}, 2: {next}}
	m.Update(movieKey("m"))
	_, write := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if _, again := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); again != nil {
		t.Fatal("double submission while the explicit mark was being saved")
	}
	finishMovieLoad(t, m, write)
	if len(s.episodes) != 1 || s.episodes[0] != first || s.id != 42 || s.watched+s.watchlist != 0 {
		t.Fatal("the manual completion was not a single operation on the exact show/episode")
	}
	if m.status.confirmed == nil || *m.status.confirmed.episode != first || m.notice == "" || m.problem != "cleanup failed" || !m.shelfStale || m.episodes()[m.cursor[movieEpisodes]] != next {
		t.Fatalf("lost confirmed history, error, or resume navigation: %s", m.View())
	}
}

func TestTraktWatchlistCancelAndWriteFailure(t *testing.T) {
	s := &trackerStub{}
	m := trackingPicker(s, trakt.Title{Name: "The Gift", Kind: "movie", ID: 4})
	if _, cmd := m.Update(movieKey("w")); cmd != nil {
		t.Fatal("confirming an exact identity should not require a request")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.track != nil || s.watchlist != 0 {
		t.Fatal("canceled confirmation wrote")
	}
	m.Update(movieKey("w"))
	_, write := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	finishMovieLoad(t, m, write)
	if s.id != 4 || s.watchlist != 1 || s.watched != 0 {
		t.Fatalf("wrote wrong title or action: %+v", s)
	}
	s.writeErr = errors.New("watchlist limit")
	m.Update(movieKey("w"))
	_, write = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	finishMovieLoad(t, m, write)
	if m.notice != "" || m.problem != "watchlist limit" {
		t.Fatalf("write failure presented as success: %s", m.View())
	}
}

func TestTraktIsOptionalAndNeverWritesOnPlay(t *testing.T) {
	a := &movieAccountStub{trackerStub: &trackerStub{}}
	m := newMoviePicker("", &movieFixture{}, a, nil, nil)
	m.stage, m.view, m.titles = movieTitles, movieRecent, []trakt.Title{{Name: "Test", Kind: "movie", ID: 42}}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc}) // skip the welcome offer
	for _, key := range []string{"w", "m"} {
		_, cmd := m.Update(movieKey(key))
		if cmd != nil || m.track != nil || !strings.Contains(m.View(), "Continue without an account") {
			t.Fatalf("%s should offer connection without starting it: %s", key, m.View())
		}
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	}
	for _, picker := range []*moviePicker{m, trackingPicker(a.trackerStub, m.titles[0])} {
		_, cmd := picker.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if !picker.play || cmd == nil || picker.track != nil || a.watched != 0 || a.watchlist != 0 || len(a.episodes) > 0 {
			t.Fatal("opening mpv should not track a title, regardless of account status")
		}
	}
}

package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
)

func warmPicker(t *testing.T, n int) (*moviePicker, map[posterKey]int) {
	t.Helper()
	titles := make([]trakt.Title, n)
	for i := range titles {
		titles[i] = trakt.Title{Name: fmt.Sprintf("Title %d", i), ID: i + 1, Kind: "movie", Overview: "Known details", PosterURL: fmt.Sprintf("https://media.trakt.tv/movies/%d/medium/poster.webp", i+1)}
	}
	m := &moviePicker{MovieState: &MovieState{visited: true, stage: movieTitles, view: movieResults, titles: titles}, width: 100, height: 32}
	calls := make(map[posterKey]int)
	m.posterQueue.prepare = func(ctx context.Context, k posterKey) (posterFrame, error) {
		if err := ctx.Err(); err != nil {
			return posterFrame{}, err
		}
		calls[k]++
		return posterFrame{text: "art: " + k.url}, nil
	}
	t.Cleanup(m.stopPreview)
	t.Cleanup(m.stopPosterJobs)
	m.syncPreview() // deliberately do not fire the metadata/account debounce
	return m, calls
}

// Drain artwork commands deterministically. No HTTP, player, account or real
// renderer is needed. A runaway reschedule is a failure rather than a hung test.
func settlePosters(t *testing.T, m *moviePicker, cmd tea.Cmd) {
	t.Helper()
	pending := []tea.Cmd{cmd}
	for n := 0; len(pending) > 0; n++ {
		if n > 150 {
			t.Fatal("poster queue didn't settle")
		}
		var c tea.Cmd
		c, pending = pending[0], pending[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			pending = append(pending, msg...)
		case posterDone:
			_, more := m.Update(msg)
			pending = append(pending, more)
		case moviePreviewDue:
			// Don't deliver the focused metadata/status lookup: neighbors should
			// already warm from the URLs returned by the shelf itself.
		default:
			t.Fatalf("unexpected non-artwork command: %T", msg)
		}
		if len(m.posterQueue.jobs) > moviePosterWorkers {
			t.Fatal("worker limit exceeded")
		}
	}
}

func TestPostersWarmVisibleMoviesAndSeriesWithoutFocus(t *testing.T) {
	m, calls := warmPicker(t, 60)
	catalog := &previewCatalog{}
	account := &statusAccount{movieAccountStub: movieAccountStub{connected: true}}
	m.catalog, m.account, m.connected = catalog, account, true
	m.titles[1].Kind = "series"
	m.titles[1].ID = m.titles[0].ID // same numeric ID is not a shared image
	m.titles[3].PosterURL = m.titles[1].PosterURL
	m.titles[4].PosterURL = "https://unrelated.invalid/not-a-poster"
	keys := m.posterTargets()
	if len(keys) > moviePosterWindow || keys[0].url != m.titles[0].PosterURL || keys[1].url != m.titles[1].PosterURL {
		t.Fatalf("unexpected window: %v", keys)
	}
	cmd := m.syncPosters()
	if len(m.posterQueue.jobs) != 3 {
		t.Fatalf("expected bounded first batch, got %d", len(m.posterQueue.jobs))
	}
	settlePosters(t, m, cmd)
	if len(calls) != len(keys) || len(calls) < 3 {
		t.Fatalf("didn't warm neighbors: %v", calls)
	}
	for _, k := range keys {
		if calls[k] != 1 {
			t.Errorf("prepared %v %d times", k, calls[k])
		}
	}
	if len(catalog.calls) != 0 || account.shelfCalls != 0 || len(account.movieReads) != 0 || len(account.seriesReads) != 0 {
		t.Fatal("artwork preloading looked up catalog or account data for neighboring rows")
	}
	if m.preview.art != "art: "+keys[0].url {
		t.Fatalf("neighbor painted over focus: %q", m.preview.art)
	}
	// Move without firing even one deferred command. The new poster is present
	// immediately and returning to the first result doesn't prepare it again.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.preview.art != "art: "+keys[1].url {
		t.Fatal("warmed series poster did not appear on the navigation update")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.preview.art != "art: "+keys[0].url || calls[keys[0]] != 1 {
		t.Fatal("revisit unnecessarily rerendered movie poster")
	}
	m.stopPosterJobs()
	m.stopPreview()
	back := newMoviePicker("", &movieFixture{}, nil, nil, m.MovieState)
	back.width, back.height = m.width, m.height
	t.Cleanup(back.stopPreview)
	t.Cleanup(back.stopPosterJobs)
	back.syncPreview()
	back.syncPosters()
	if back.preview.art != "art: "+keys[0].url {
		t.Fatal("Tab round-trip lost rendered artwork")
	}
}

func TestWatchedShelfWarmsPostersBeforeCursorMoves(t *testing.T) {
	m, calls := warmPicker(t, 60)
	films := m.titles
	for i := range films {
		films[i].Overview = ""
	} // images, not full summaries
	films[1].Name = films[0].Name
	a := &movieAccountStub{connected: true, films: films}
	m.account, m.connected, m.catalog = a, true, &previewCatalog{}
	load := m.showView(movieWatched)
	_, work := m.Update(load())
	settlePosters(t, m, work)
	if len(calls) != moviePosterWindow || a.filmsCalls != 1 || len(m.catalog.(*previewCatalog).calls) != 0 {
		t.Fatalf("before navigation: %d posters, %d watched shelf reads, unexpected detail lookup", len(calls), a.filmsCalls)
	}
	for _, film := range films[:moviePosterWindow] {
		key := posterKey{url: film.PosterURL, cols: m.preview.focus.cols, rows: m.preview.focus.rows}
		if calls[key] != 1 {
			t.Fatalf("expected one render for visible movie %d, got %d", film.ID, calls[key])
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if want := "art: " + films[1].PosterURL; m.preview.art != want || len(calls) != moviePosterWindow {
		t.Fatalf("expected warmed frame for selected movie immediately, got %q", m.preview.art)
	}
}

func TestPostersCancelObsoleteWorkAndRespectDimensions(t *testing.T) {
	m, calls := warmPicker(t, 60)
	cmd := m.syncPosters()
	initial := cmd().(tea.BatchMsg)
	first := initial[0]().(posterDone)
	m.cursor[movieTitles] = 59
	m.syncPreview()
	m.syncPosters()
	if !first.task.stopped {
		t.Fatal("leaving viewport did not cancel its jobs")
	}
	_, next := m.Update(first)
	if m.preview.art != "" {
		t.Fatal("obsolete completion painted wrong row")
	}
	var rest []tea.Cmd
	rest = append(rest, next)
	rest = append(rest, initial[1:]...)
	settlePosters(t, m, tea.Batch(rest...))
	key := m.posterTargets()[0]
	if calls[key] != 1 || m.preview.art != "art: "+key.url {
		t.Fatalf("lost selected poster: %+v", calls)
	}
	m.width, m.height = 46, 22
	m.syncPreview()
	newKey := m.posterTargets()[0]
	if key == newKey || m.preview.art != "" {
		t.Fatal("resize reused an incorrectly sized render")
	}
	settlePosters(t, m, m.syncPosters())
	if calls[newKey] != 1 {
		t.Fatal("missing render for new cell dimensions")
	}
	// No speculative work behind a sign-in prompt or after the picker is gone.
	m.offerLogin()
	m.syncPreview()
	if cmd := m.syncPosters(); cmd != nil || len(m.posterTargets()) != 0 {
		t.Fatal("poster window survived account dialog")
	}
	m.stopPosterJobs()
	if _, cmd := m.Update(first); cmd != nil {
		t.Fatal("closed queue accepted an old task")
	}
}

func TestPosterQueueFailuresAndBounds(t *testing.T) {
	m, calls := warmPicker(t, 3)
	m.posterQueue.prepare = func(_ context.Context, k posterKey) (posterFrame, error) {
		calls[k]++
		return posterFrame{}, errors.New("offline")
	}
	key := m.posterTargets()[0]
	settlePosters(t, m, m.syncPosters())
	if !m.preview.posterFailed || calls[key] != 1 {
		t.Fatal("focused fetch failure not reported")
	}
	m.cursor[movieTitles] = 1
	m.syncPreview()
	settlePosters(t, m, m.syncPosters())
	m.cursor[movieTitles] = 0
	m.syncPreview()
	settlePosters(t, m, m.syncPosters())
	if calls[key] != 1 {
		t.Fatal("failed poster retried on each move")
	}
	for i := range m.frames {
		if m.frames[i].key == key {
			m.frames[i].retry = time.Now().Add(-time.Second)
		}
	}
	settlePosters(t, m, m.syncPosters())
	if calls[key] != 2 {
		t.Fatal("failed poster not retryable after backoff")
	}
	var c posterFrames
	for i := range 40 {
		c.put(posterItem{key: posterKey{url: fmt.Sprint(i)}})
	}
	if len(c) > 24 {
		t.Fatal("unbounded frame count")
	}
	heavy := strings.Repeat("a", moviePosterMemory/2+1)
	for i := range 3 {
		c.put(posterItem{key: posterKey{url: fmt.Sprint(i + 50)}, frame: posterFrame{text: heavy}})
	}
	total := 0
	for _, v := range c {
		total += v.frame.bytes()
	}
	if total > moviePosterMemory {
		t.Fatal("unbounded native/frame cache")
	}
}

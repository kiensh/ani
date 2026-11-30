package tui

import (
	"context"
	"fmt"
	"time"

	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
)

type movieDetailSource interface {
	TitleDetails(context.Context, trakt.Title) (trakt.Title, error)
}

// Numeric Trakt IDs are unique per media kind, not across movies and shows.
type previewID struct {
	kind string
	id   int
}

func previewKey(t trakt.Title) previewID { return previewID{t.Kind, t.ID} }

type previewEntry struct {
	title      previewID
	details    trakt.Title
	hasDetails bool
	poster     []byte // compressed image, reused when resizing or revisiting this title
}

type previewFocus struct {
	title      previewID
	cols, rows int
}
type moviePreview struct {
	entries                                    []previewEntry // bounded, recent titles only; mutated on the UI goroutine
	focus                                      previewFocus
	generation                                 int
	ctx                                        context.Context
	cancel                                     context.CancelFunc
	art                                        string
	posterStarted, posterFailed, detailsFailed bool
	statusStarted                              bool
}

type moviePreviewDue int
type movieDetailMsg struct {
	generation int
	details    trakt.Title
	err        error
}
type movieArtMsg struct {
	generation int
	data       []byte
	upload     [][]byte
	text       string
	err        error
}

func (p *moviePreview) entry() *previewEntry {
	for i := range p.entries {
		if p.entries[i].title == p.focus.title {
			return &p.entries[i]
		}
	}
	const maxEntries = 8
	if len(p.entries) == maxEntries {
		copy(p.entries, p.entries[1:])
		p.entries = p.entries[:maxEntries-1]
	}
	p.entries = append(p.entries, previewEntry{title: p.focus.title})
	return &p.entries[len(p.entries)-1]
}

func (m *moviePicker) stopPreview() {
	p := &m.preview
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.focus = previewFocus{}
	p.art = ""
	p.posterStarted, p.posterFailed, p.detailsFailed, p.statusStarted = false, false, false, false
}

func (m *moviePicker) focusedMovie() (trakt.Title, bool) {
	if m.stage == movieSearch || m.cursor[movieTitles] < 0 || m.cursor[movieTitles] >= len(m.titles) {
		return trakt.Title{}, false
	}
	return m.titles[m.cursor[movieTitles]], true
}

func (m *moviePicker) syncPreview() tea.Cmd {
	p := &m.preview
	t, ok := m.focusedMovie()
	loadingShelf := m.cancel != nil && m.view.accountShelf() && m.stage == movieTitles
	if !ok || t.ID <= 0 || m.width < 1 || m.height < 1 || m.play || m.source != "" || loadingShelf || m.dialog.mode != movieAccountClosed || m.track != nil || m.subPrompt != nil {
		m.stopPreview()
		return nil
	}
	m.expireStatus()
	l := layoutBrowser(m.width, m.height)
	key := previewFocus{previewKey(t), l.coverCols, l.coverRows}
	if p.focus == key {
		return nil
	}
	m.stopPreview()
	p.focus = key
	_, canLoad := m.catalog.(movieDetailSource)
	if !canLoad && t.PosterURL == "" && (!m.connected || m.account == nil) {
		return nil
	}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.generation++
	id := p.generation
	// Don't request title pages for every row skipped by held arrow keys.
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return moviePreviewDue(id) })
}

func (m *moviePicker) posterCmd(url string) tea.Cmd {
	p := &m.preview
	if p.posterStarted || p.focus.rows < 1 || !trakt.ValidPosterURL(url) {
		return nil
	}
	p.posterStarted = true
	id, ctx, size, data := p.generation, p.ctx, p.focus, p.entry().poster
	return func() tea.Msg {
		if len(data) == 0 {
			var err error
			data, err = fetchMoviePoster(ctx, url)
			if err != nil {
				return movieArtMsg{generation: id, err: err}
			}
		}
		upload, text, err := renderMoviePoster(ctx, data, size.cols, size.rows)
		return movieArtMsg{id, data, upload, text, err}
	}
}

// Preview messages never use the catalog/account request slot: preview failures
// and rapid focus changes must not interrupt browsing, playback or device login.
func (m *moviePicker) updateWithPreview(msg tea.Msg) (tea.Model, tea.Cmd) {
	p := &m.preview
	valid := func(id int) bool { return p.cancel != nil && id == p.generation }
	switch msg := msg.(type) {
	case moviePreviewDue:
		if !valid(int(msg)) {
			return m, nil
		}
		t, ok := m.focusedMovie()
		if !ok {
			return m, nil
		}
		e := p.entry()
		url := t.PosterURL
		if url == "" {
			url = e.details.PosterURL
		}
		var details tea.Cmd
		if source, ok := m.catalog.(movieDetailSource); ok && !e.hasDetails && (t.Overview == "" || t.PosterURL == "") {
			ctx, id := p.ctx, p.generation
			details = func() tea.Msg { d, err := source.TitleDetails(ctx, t); return movieDetailMsg{id, d, err} }
		}
		var status tea.Cmd
		if !p.statusStarted {
			p.statusStarted = true
			status = m.statusCmd(t)
		}
		return m, tea.Batch(details, m.posterCmd(url), status)
	case movieWatchlistStatusMsg:
		if valid(msg.generation) && m.connected {
			if msg.err == nil {
				m.status.watchlist = msg.ids
			} else {
				m.status.listRetry = time.Now().Add(statusBackoff)
			}
		}
		return m, nil
	case movieHistoryStatusMsg:
		if valid(msg.generation) && m.connected && msg.key == p.focus.title {
			if m.status.history == nil {
				m.status.history = make(map[previewID]movieHistoryStatus)
			}
			if msg.err != nil {
				msg.status = movieHistoryStatus{retry: time.Now().Add(statusBackoff)}
			}
			m.status.history[msg.key] = msg.status
		}
		return m, nil
	case movieDetailMsg:
		if !valid(msg.generation) {
			return m, nil
		}
		if msg.err != nil || previewKey(msg.details) != p.focus.title {
			p.detailsFailed = true
			return m, nil
		}
		e := p.entry()
		e.details, e.hasDetails = msg.details, true
		return m, m.posterCmd(msg.details.PosterURL)
	case movieArtMsg:
		if !valid(msg.generation) {
			return m, nil
		}
		if msg.err != nil {
			p.posterFailed = true
			return m, nil
		}
		p.entry().poster = msg.data
		p.art = msg.text
		// Stale renders must not write to the terminal after Tab, mpv or resize.
		if len(msg.upload) > 0 {
			WriteUpload(msg.upload)
		}
		return m, nil
	}
	model, cmd := m.update(msg)
	return model, tea.Batch(cmd, m.syncPreview())
}

func (m *moviePicker) previewText(l browserLayout) string {
	t, ok := m.focusedMovie()
	if !ok {
		return detailCard{note: "No item selected"}.render(l.detailW, l.detailH)
	}
	p := &m.preview
	d := t // full catalog/list rows can render immediately, including private shelves
	ready := d.Overview != "" && d.PosterURL != ""
	if p.focus.title == previewKey(t) && t.ID > 0 {
		for _, e := range p.entries {
			if e.title == p.focus.title && e.hasDetails {
				// List snapshots and summaries can be independently sparse. Keep
				// inline metadata if the focused summary returns only artwork.
				x := e.details
				if x.Overview != "" {
					d.Overview = x.Overview
				}
				if x.PosterURL != "" {
					d.PosterURL = x.PosterURL
				}
				if x.Year > 0 {
					d.Year = x.Year
				}
				if x.Genres != "" {
					d.Genres = x.Genres
				}
				if x.Runtime > 0 {
					d.Runtime = x.Runtime
				}
				if x.Rating > 0 {
					d.Rating = x.Rating
				}
				ready = true
				break
			}
		}
	}
	kind := "Movie"
	if t.Kind == "series" {
		kind = "TV series"
	}
	card := detailCard{
		title:    t.Name,
		status:   m.statusLines(t),
		score:    detailScore{average: d.Rating},
		genres:   d.Genres,
		release:  detailRelease{kind: kind, year: d.Year, minutes: d.Runtime},
		overview: d.Overview,
	}
	if m.stage == movieEpisodes && len(m.episodes()) > 0 {
		e := m.episodes()[m.cursor[movieEpisodes]]
		card.episode = fmt.Sprintf("S%02dE%02d · %s", e.Season, e.Number, e.Name)
	}
	if l.coverRows > 0 && p.focus.title == previewKey(t) {
		card.poster = p.art
		if card.poster == "" && (p.posterFailed || (ready && d.PosterURL == "")) {
			card.posterNote = "Poster unavailable"
		}
	}
	if d.Overview == "" && !ready {
		if p.detailsFailed {
			card.note = "Details unavailable"
		} else {
			card.note = "Loading details…"
		}
	}
	return card.render(l.detailW, l.detailH)
}

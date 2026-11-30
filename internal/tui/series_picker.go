package tui

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"ani/internal/animetosho"
)

// seriesMetaMsg carries the focused series' detail (year, episode count) and the
// local path of its downloaded cover ("" if none).
type seriesMetaMsg struct {
	aid       int
	year      string
	episodes  int
	coverPath string
}

// seriesPicker is the manual AnimeTosho-series fallback: a two-pane screen (list
// + preview) shown when auto AniDB-id resolution fails, so the user can pick the
// right series. The choice is cached by the caller (malID → aid).
type seriesPicker struct {
	header string // MAL title being resolved (header context)
	series []animetosho.SeriesSummary

	cursor  int
	topItem int

	browserLayout

	// per-aid cached detail + downloaded cover file path ("" = fetched, no cover).
	year       map[int]string
	episodes   map[int]int
	coverFiles map[int]string // aid → temp file path (or "" once fetched)
	coverText  string         // rendered cover placeholder for the focused series

	result struct {
		aid int
		ok  bool
	}
}

func newSeriesPicker(header string, series []animetosho.SeriesSummary) *seriesPicker {
	return &seriesPicker{
		header:     header,
		series:     series,
		year:       map[int]string{},
		episodes:   map[int]int{},
		coverFiles: map[int]string{},
	}
}

func (m *seriesPicker) Init() tea.Cmd { return m.focusCmd() }

func (m *seriesPicker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.browserLayout = layoutBrowser(msg.Width, msg.Height)
		m.fixScroll()
		return m, m.focusCmd()
	case seriesMetaMsg:
		m.year[msg.aid] = msg.year
		m.episodes[msg.aid] = msg.episodes
		m.coverFiles[msg.aid] = msg.coverPath
		if len(m.series) > 0 && msg.aid == m.series[m.cursor].AnidbAID {
			return m, m.renderCoverCmd()
		}
		return m, nil
	case coverTextMsg:
		m.coverText = msg.text
		return m, nil
	case tea.KeyMsg:
		if pos, ok := moveList(msg.String(), m.cursor, len(m.series), m.pageSize()); ok {
			m.cursor = pos
			m.fixScroll()
			return m, m.focusCmd()
		}
		switch msg.String() {
		case "enter":
			if len(m.series) > 0 {
				m.result.aid = m.series[m.cursor].AnidbAID
				m.result.ok = true
			}
			return m, tea.Quit
		case "esc", "ctrl+c", "q":
			m.result.ok = false
			return m, tea.Quit

		}
	}
	return m, nil
}

// focusCmd fetches the focused series' detail + cover once (cached per aid), then
// renders the cover.
func (m *seriesPicker) focusCmd() tea.Cmd {
	if len(m.series) == 0 {
		return nil
	}
	aid := m.series[m.cursor].AnidbAID
	if _, ok := m.coverFiles[aid]; ok {
		return m.renderCoverCmd() // already fetched (cover or none) → render
	}
	return func() tea.Msg {
		_, year, eps, pic, _ := animetosho.SeriesMeta(aid)
		path := ""
		if pic != "" {
			path = downloadCoverFile(pic) // pic is already the full URL (SeriesMeta prepends CoverBase)
		}
		return seriesMetaMsg{aid: aid, year: year, episodes: eps, coverPath: path}
	}
}

// renderCoverCmd renders the focused series' cached cover file (re-runs kitten so
// the image re-displays after other covers were shown).
func (m *seriesPicker) renderCoverCmd() tea.Cmd {
	if len(m.series) == 0 {
		return nil
	}
	aid := m.series[m.cursor].AnidbAID
	path := m.coverFiles[aid]
	cols, rows := m.coverCols, m.coverRows
	if path == "" || cols <= 0 || rows <= 0 {
		return func() tea.Msg { return coverTextMsg{text: ""} }
	}
	return func() tea.Msg {
		upload, text, err := RenderCoverPlaceholder(path, cols, rows)
		if err != nil {
			return coverTextMsg{text: ""}
		}
		WriteUpload(upload)
		return coverTextMsg{text: text, key: aid}
	}
}

func (m *seriesPicker) View() string { return renderBrowser(m.width, m.height, m) }

func (m *seriesPicker) browserPage(l browserLayout) browserPage {
	p := browserPage{source: MediaAnime, provider: "AnimeTosho", summary: "Choose a matching series", badges: "MAL selection: " + m.header, help: "j/k move  Enter choose AniDB series  Esc cancel"}
	p.list = browserList{title: browserListTitle("AnimeTosho series", len(m.series)), count: len(m.series), cursor: m.cursor, top: m.topItem, row: func(i int) string { return m.series[i].Title }, empty: "No AnimeTosho series found"}
	if len(m.series) > 0 {
		cur := m.series[m.cursor]
		info := []string{fmt.Sprintf("AniDB #%d", cur.AnidbAID)}
		if cur.TorrentCount > 0 {
			info = append(info, fmt.Sprintf("%d torrents", cur.TorrentCount))
		}
		if fields := strings.Fields(cur.LatestRelease); len(fields) > 0 {
			info = append(info, "latest "+fields[0])
		}
		if y := m.year[cur.AnidbAID]; y != "" {
			info = append(info, y)
		}
		if eps := m.episodes[cur.AnidbAID]; eps > 0 {
			info = append(info, fmt.Sprintf("%d episodes", eps))
		}
		p.preview = detailCard{title: cur.Title, poster: m.coverText, overview: strings.Join(info, " · ")}.render(l.detailW, l.detailH)
	}
	return p
}

func (m *seriesPicker) fixScroll() {
	m.topItem = clampTop(m.cursor, m.topItem, m.pageSize(), len(m.series))
}

// Cleanup removes downloaded cover temp files.
func (m *seriesPicker) Cleanup() {
	for _, p := range m.coverFiles {
		if p != "" {
			os.Remove(p)
		}
	}
}

// downloadCoverFile fetches a cover URL into a temp file and returns its path
// ("" on any failure).
func downloadCoverFile(url string) string {
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	tmp, err := os.CreateTemp("", "ani-seriescover-*"+coverExt(url))
	if err != nil {
		return ""
	}
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return ""
	}
	tmp.Close()
	return tmp.Name()
}

func quote(s string) string { return "\"" + s + "\"" }

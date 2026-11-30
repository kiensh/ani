package tui

import (
	"slices"
	"strings"
	"testing"

	"ani/internal/mal"
	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// A source adapter can change its rows/status/commands, not the footprint of
// the reader. Verify actual picker Views, not two mock browser pages.
func TestBrowseAndMenusUseAnimePanes(t *testing.T) {
	a := newAnimePickerForTest()
	a.filter.Status = "All"
	a.applyStatus = func(int, int, StatusAction) bool { return false }
	loadAnime(a, []mal.Item{{Title: "One", MalID: 1, ListStatus: "watching"}, {Title: "Two", MalID: 2, ListStatus: "completed"}})
	m := newMoviePicker("", &movieFixture{}, &movieAccountStub{connected: true}, nil, nil)
	m.stage, m.view = movieTitles, movieResults
	m.titles = []trakt.Title{{Name: "One", ID: 1, Kind: "movie"}, {Name: "Two", ID: 2, Kind: "movie"}}
	t.Cleanup(m.stopPreview)
	frame := func(v string) []int {
		var coords []int
		for i, line := range strings.Split(v, "\n") {
			if strings.Contains(line, "╭") {
				coords = append(coords, i, lipgloss.Width(strings.SplitN(line, "╮", 2)[0]), strings.Count(line, "╭"))
			}
		}
		return coords
	}
	for _, sz := range []tea.WindowSizeMsg{{Width: 110, Height: 30}, {Width: 51, Height: 24}} {
		var expected []int
		for _, p := range []tea.Model{a, m} {
			p.Update(sz)
			p.Update(homeMsg())
			normal := p.View()
			f := frame(normal)
			if expected == nil {
				expected = f
			}
			if !slices.Equal(f, expected) {
				t.Fatalf("normal browse panes differ: %v vs %v", f, expected)
			}
			for _, open := range []tea.KeyMsg{keyMsg(':'), {Type: tea.KeySpace}} {
				p.Update(open)
				v := p.View()
				if !slices.Equal(frame(v), f) || !strings.Contains(v, "Selected: One") || !strings.HasPrefix(v, "Source:") {
					t.Fatalf("mode switch replaced or moved browser panes:\n%s", v)
				}
				if sz.Width >= 66 && (!strings.Contains(v, "MAL:") && !strings.Contains(v, "My Watchlist:")) {
					t.Fatalf("selection status lost in overlay: %s", v)
				}
				p.Update(escMsg())
				if p.View() != normal {
					t.Fatalf("back didn't restore the browse UI:\n%s", p.View())
				}
			}
			p.Update(upMsg())
			p.Update(keyMsg(':'))
			if !strings.Contains(p.View(), "Selected: Two") {
				t.Fatal("both lists must use Anime's wrap-around cursor")
			}
			p.Update(escMsg())
		}
	}
}

package tui

import (
	"strings"
	"testing"

	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
)

func TestWatchedPromptShowsExactItemAndDecision(t *testing.T) {
	movie := trakt.Title{Kind: "movie", Name: "Example Film", Year: 2015, ID: 17}
	show := trakt.Title{Kind: "series", Name: "Example Show", Year: 2026, ID: 21}
	ep := &trakt.Episode{ID: 319, Season: 2, Number: 7}
	for _, tc := range []struct {
		name   string
		title  trakt.Title
		ep     *trakt.Episode
		labels []string
	}{
		{"movie", movie, nil, []string{"Mark as watched on Trakt?", "Example Film (2015)", "My Watchlist"}},
		{"episode", show, ep, []string{"S02E07", "Example Show (2026)", "only this episode"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range []tea.KeyMsg{movieKey("y"), enterMsg(), movieKey("n"), escMsg(), {Type: tea.KeyCtrlC}} {
				m := watchedPrompt(tc.title, tc.ep, 95)
				m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
				view := m.View()
				for _, label := range append(tc.labels, "Closed at 95%", "Esc") {
					if !strings.Contains(view, label) {
						t.Fatalf("missing %q in %s", label, view)
					}
				}
				m.Update(key)
				want := key.String() == "y" || key.String() == "enter"
				if m.result != want || (m.phase == phaseDone) != want {
					t.Errorf("%s: result=%t, phase=%v", key.String(), m.result, m.phase)
				}
			}
		})
	}
}

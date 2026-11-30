package tui

import (
	"slices"
	"strings"
	"testing"

	"ani/internal/mal"
	"ani/internal/playable"
	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func TestCommandScreenUsesSameFrameAndKeys(t *testing.T) {
	a := newAnimePickerForTest()
	a.filter.Status = "All"
	loadAnime(a, []mal.Item{{Title: "Example", MalID: 42, ListStatus: "watching", WatchedEps: 1, TotalEps: 3}})
	r := newReleasePicker(&mal.Item{Title: "Example", MalID: 42, ListStatus: "watching", WatchedEps: 1, TotalEps: 3}, "", "", "newest", nil, false, nil, nil, nil, 1, false)
	r.view = []*playable.Release{{Title: "Example"}}
	r.fetching = false
	m := newMoviePicker("", &movieFixture{}, &movieAccountStub{connected: true}, nil, nil)
	m.stage, m.view, m.titles = movieTitles, movieResults, []trakt.Title{{Name: "Example", Kind: "movie", ID: 6}}
	t.Cleanup(m.stopPreview)
	for _, size := range []tea.WindowSizeMsg{{Width: 100, Height: 26}, {Width: 48, Height: 22}, {Width: 33, Height: 12}} {
		var firstFrame []int
		for _, tc := range []struct {
			name    string
			picker  tea.Model
			palette *Palette
		}{{"anime", a, &a.palette}, {"release", r, &r.palette}, {"movie", m, &m.palette}} {
			tc.picker.Update(size)
			tc.picker.Update(keyMsg(':'))
			if !tc.palette.Active() {
				t.Fatalf("%s did not open", tc.name)
			}
			out := tc.picker.View()
			lines := strings.Split(out, "\n")
			if !strings.HasPrefix(out, "Source:") || !strings.Contains(out, "Commands") || !strings.Contains(lines[1], "Selected: Example") || !strings.Contains(lines[len(lines)-1], "Enter run") || !strings.Contains(lines[len(lines)-1], "Esc close") {
				t.Errorf("%s inconsistent screen:\n%s", tc.name, out)
			}
			if lipgloss.Width(out) > size.Width || len(lines) != size.Height {
				t.Errorf("%s over/undersized: %dx%d vs %dx%d", tc.name, lipgloss.Width(out), len(lines), size.Width, size.Height)
			}
			var frame []int
			for i, line := range lines {
				if strings.ContainsAny(line, "╭╰") {
					frame = append(frame, i, strings.Count(line, "╭"), strings.Count(line, "╰"))
				}
			}
			if size.Height >= 18 {
				wantStatus := "MAL:"
				if tc.name == "movie" {
					wantStatus = "My Watchlist:"
				}
				if !strings.Contains(out, wantStatus) {
					t.Fatalf("%s command screen lost the selected item's account status:\n%s", tc.name, out)
				}
			}
			if firstFrame == nil {
				firstFrame = frame
			} else if !slices.Equal(firstFrame, frame) {
				t.Errorf("%s has different pane positions: %v vs %v", tc.name, frame, firstFrame)
			}
			tc.picker.Update(keyRunes("source"))
			tc.picker.Update(tabMsg())
			if !tc.palette.Active() || string(tc.palette.input) != "source" {
				t.Fatalf("%s Tab escaped the palette", tc.name)
			}
			tc.picker.Update(escMsg())
			if tc.palette.Active() {
				t.Fatal("Esc didn't close")
			}
			tc.picker.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
			if !tc.palette.Active() {
				t.Fatalf("%s did not open with Ctrl+P", tc.name)
			}
			tc.picker.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
			if tc.palette.Active() {
				t.Fatal("Ctrl+P didn't close")
			}
		}
	}
}

func TestCommandGroupsAndClipping(t *testing.T) {
	var p Palette
	provided := []Command{{Category: "Account", Title: "Connect"}, {Category: "Actions", Title: "First action"}, {Category: "Source", Title: "Anime"}, {Category: "View", Title: "Season"}, {Category: "Actions", Title: "Second action"}}
	p.Open(provided)
	if provided[0].Category != "Account" {
		t.Fatal("Open modified caller's commands")
	}
	var got []string
	for _, c := range p.all {
		got = append(got, c.Title)
	}
	if !slices.Equal(got, []string{"Anime", "Season", "First action", "Second action", "Connect"}) {
		t.Fatalf("unexpected order: %v", got)
	}
	p.HandleKey(keyRunes(strings.Repeat("界", 150) + "end"))
	for _, size := range [][2]int{{62, 24}, {100, 32}, {25, 8}, {7, 4}} {
		out := layoutBrowser(size[0], size[1]).render(browserPage{source: MediaAnime, selected: strings.Repeat("界", 100), palette: &p})
		if lipgloss.Width(out) > size[0] || lipgloss.Height(out) > size[1] {
			t.Errorf("oversized %v: %dx%d", size, lipgloss.Width(out), lipgloss.Height(out))
		}
		if !strings.Contains(out, "end▏") {
			t.Errorf("last edited characters not visible at %v:\n%s", size, out)
		}
	}
}

func TestAnimeFiltersCanOpenCommandsWithoutLosingDraft(t *testing.T) {
	a := newAnimePickerForTest()
	r := newReleasePicker(nil, "", "", "newest", nil, true, nil, nil, nil, 0, false)
	for _, tc := range []struct {
		p     tea.Model
		menu  *Palette
		query *string
	}{{a, &a.palette, &a.filter.FuzzyText}, {r, &r.palette, &r.filter.FuzzyText}} {
		tc.p.Update(keyMsg('/'))
		tc.p.Update(keyMsg('A'))
		tc.p.Update(keyMsg(':'))
		tc.p.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
		if !tc.menu.Active() || *tc.query != "A:" {
			t.Fatal("Ctrl+P did not preserve the filter draft")
		}
		tc.p.Update(escMsg())
		tc.p.Update(keyMsg('B'))
		if *tc.query != "A:B" {
			t.Fatal("Esc didn't return to the filter")
		}
	}
}

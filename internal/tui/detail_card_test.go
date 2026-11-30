package tui

import (
	"strings"
	"testing"

	"ani/internal/mal"
	"ani/internal/trakt"
	"github.com/charmbracelet/lipgloss"
)

func TestDetailCardFitsPosterIntactOrOmitsIt(t *testing.T) {
	// Kitty encodes coordinates in combining marks and an image ID in SGR.
	// The complete byte sequence must survive, including trailing spaces.
	const cell = "\U0010eeee\u0305\u030d"
	row := "\x1b[38;2;1;2;3m" + strings.Repeat(cell, 16) + " "
	poster := row + "\n" + row
	w := lipgloss.Width(poster)
	c := detailCard{poster: poster, title: "A title", status: []string{"Watched: yes"}}
	for _, tc := range []struct {
		name          string
		width, height int
		fits          bool
	}{
		{"exact fit", w, 6, true},
		{"too narrow", w - 1, 6, false},
		{"too short", w, 5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := c.render(tc.width, tc.height)
			if tc.fits && !strings.HasPrefix(got, poster+"\x1b[0m\n") {
				t.Fatalf("poster was modified or moved below the title: %q", got)
			}
			if !tc.fits && strings.Contains(got, cell) {
				t.Fatalf("partial poster in a compact card: %q", got)
			}
			if lipgloss.Width(got) > tc.width || lipgloss.Height(got) != tc.height {
				t.Fatalf("card should fit width and pad to exact height: %q", got)
			}
			if !strings.Contains(got, "A title") || !strings.Contains(got, "Watched: yes") {
				t.Fatalf("poster displaced the selection or account status: %q", got)
			}
		})
	}
}

func TestDetailCardPrioritizesAccountFacts(t *testing.T) {
	c := detailCard{
		title:    "An exceptionally long title spanning multiple rows",
		poster:   "artwork",
		status:   []string{"Watched: yes", "My Watchlist: no"},
		score:    detailScore{average: 8.5},
		genres:   "Drama",
		overview: "A long, low-priority synopsis",
	}
	for _, tc := range []struct {
		width, height int
		want          []string
	}{
		{38, 1, []string{"Watched: yes · My Watchlist: no"}},
		{19, 2, []string{"Watched: yes", "My Watchlist: no"}},
		{19, 3, []string{"An exceptionally", "Watched: yes", "My Watchlist: no"}},
		{13, 3, []string{"Watched: yes", "My Watchlist:", "no"}},
	} {
		rows := strings.Split(c.render(tc.width, tc.height), "\n")
		if len(rows) != len(tc.want) {
			t.Fatalf("%dx%d: got %q", tc.width, tc.height, rows)
		}
		for i, want := range tc.want {
			if !strings.Contains(rows[i], want) {
				t.Errorf("%dx%d row %d: want %q in %q", tc.width, tc.height, i, want, rows[i])
			}
		}
	}
}

func TestPickersComposeTheSameDetailCard(t *testing.T) {
	const title, poster, genres = "Shared selection", "poster", "Mystery"
	anime := &animePicker{
		view:  []mal.Item{{MalID: 1, Title: title, ListStatus: "watching", WatchedEps: 2, TotalEps: 12, Genres: genres}},
		aired: NewAiredCache(), coverText: poster,
	}
	tv := trakt.Title{Kind: "series", ID: 1, Name: title, Genres: genres, Year: 2020, Runtime: 25}
	movie := &moviePicker{
		MovieState: &MovieState{stage: movieTitles, titles: []trakt.Title{tv}},
		preview:    moviePreview{focus: previewFocus{title: previewKey(tv)}, art: poster},
		connected:  true,
		status: movieStatus{
			watchlist: map[previewID]bool{previewKey(tv): true},
			history:   map[previewID]movieHistoryStatus{previewKey(tv): {progress: trakt.ShowProgress{Completed: 3, Aired: 5}}},
		},
	}
	layout := browserLayout{detailW: 40, detailH: 10, coverRows: 1}
	for _, tc := range []struct {
		name, card string
		fields     []string
	}{
		{"MAL", anime.renderMetadataAt(layout.detailW, layout.detailH), []string{"ep 2/12", "MAL:", "Watching"}},
		{"Trakt", movie.previewText(layout), []string{"Series: 3 watched · 5 aired", "Series · My Watchlist: yes", "2020", "25 min"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := strings.Split(tc.card, "\n")
			if len(rows) != layout.detailH || rows[0] != poster+"\x1b[0m" || rows[1] != TitleStyle.Render(title) {
				t.Fatalf("expected the same cover-first title and padded height:\n%s", tc.card)
			}
			for _, field := range append(tc.fields, GenresStyle.Render("Genres: "+genres)) {
				if !strings.Contains(tc.card, field) {
					t.Errorf("missing %q:\n%s", field, tc.card)
				}
			}
		})
	}
}

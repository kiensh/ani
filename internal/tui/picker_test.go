package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"ani/internal/mal"
	"ani/internal/playable"
)

// keyMsg builds a tea.KeyMsg for a single rune keypress.
func keyMsg(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

// downMsg / upMsg / enterMsg build navigation/confirm key messages.
func downMsg() tea.KeyMsg  { return tea.KeyMsg{Type: tea.KeyDown} }
func upMsg() tea.KeyMsg    { return tea.KeyMsg{Type: tea.KeyUp} }
func enterMsg() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyEnter} }
func escMsg() tea.KeyMsg   { return tea.KeyMsg{Type: tea.KeyEscape} }
func tabMsg() tea.KeyMsg   { return tea.KeyMsg{Type: tea.KeyTab} }
func spaceMsg() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeySpace} }

// overlaySelect positions the active anime overlay's cursor on the given label
// (robust to the menu's filtering/ordering).
func overlaySelect(t *testing.T, m *animePicker, label string) {
	t.Helper()
	for i, it := range m.overlay.items {
		if it == label {
			m.overlay.cursor = i
			return
		}
	}
	t.Fatalf("overlay item %q not found in %v", label, m.overlay.items)
}

// fetchAll returns a fetch func that always returns the given releases
// regardless of episode — lets tests inject a fixed release set.
func fetchAll(all []*playable.Release) func(int) []*playable.Release {
	return func(int) []*playable.Release { return all }
}

// loadReleases seeds a picker as if a fetch completed for its current filter
// episode, so tests can drive filters/overlays/navigation against a populated list.
func loadReleases(m *releasePicker, all []*playable.Release) {
	m.all = all
	m.groups = DistinctGroups(all)
	m.qualities = DistinctQualities(all)
	m.fetching = false
	m.cursor = 0
	m.applyFilter()
}

// animeLoadAll returns an AnimeLoad that always returns the given items.
func animeLoadAll(items []mal.Item) AnimeLoad {
	return func(AnimeSource, string, string) ([]mal.Item, error) { return items, nil }
}

// loadAnime seeds an anime picker as if a load completed for its current
// (query, season).
func loadAnime(m *animePicker, items []mal.Item) {
	m.items = items
	m.loading = false
	m.cursor = 0
	m.applyFilter()
}

func homeMsg() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyHome} }
func endMsg() tea.KeyMsg  { return tea.KeyMsg{Type: tea.KeyEnd} }

func sliceContains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// ---- anime picker ----

func TestAnimePickerRender(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "Frieren: Beyond Journey's End", TotalEps: 28, WatchedEps: 3, MeanScore: 9.3, Genres: "Adventure", CoverURL: ""},
		{MalID: 2, Title: "Re:Zero", TotalEps: 25, WatchedEps: 25, CoverURL: ""},
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	out := m.View()
	if out == "" {
		t.Fatal("View returned empty string")
	}
	_, _, label := mal.CurrentSeason()
	if !strings.Contains(out, label) {
		t.Errorf("header missing current season %q: %q", label, firstLine(out))
	}
	if m.coverRows <= 0 || m.coverCols <= 0 {
		t.Fatalf("cover dims zeroed: %dx%d", m.coverCols, m.coverRows)
	}
	lines := strings.Split(out, "\n")
	if len(lines) > 30 {
		t.Errorf("View rendered %d lines, expected <= 30 (terminal height)", len(lines))
	}
}

func TestAnimePickerSearchHeader(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "Re:Zero"}}
	m := newAnimePicker(SourceSeason, "rezero", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	out := m.View()
	if !strings.Contains(out, `Search: "rezero"`) {
		t.Errorf("search header missing: %q", firstLine(out))
	}
}

// TestAnimePickerFilterNav verifies that keys inside fuzzy filter mode become
// filter text (not navigation), and the list filters accordingly.
func TestAnimePickerFilterNav(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "Alpha"},
		{MalID: 2, Title: "Beta"},
		{MalID: 3, Title: "Gamma"},
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	m.filter.Status = "All" // this test exercises fuzzy, not the status filter
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	m.Update(keyMsg('/'))
	m.Update(keyMsg('g'))
	if m.cursor != 0 {
		t.Errorf("filter 'g' moved cursor to %v, want 0", m.cursor)
	}
	if m.filter.FuzzyText != "g" {
		t.Errorf("FuzzyText = %q, want 'g'", m.filter.FuzzyText)
	}
	if len(m.view) != 1 {
		t.Errorf("view len = %v, want 1 (only Gamma)", len(m.view))
	}
}

// TestAnimePickerFilterAllFields: the fuzzy filter matches every visible
// field, not just the title — genres, studios, season, type, list status, and
// air status are all needles ("mushoku", "toei", "fall 1999", "watching",
// "unaired"), case-insensitively.
func TestAnimePickerFilterAllFields(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "Alpha", Genres: "Adventure, Fantasy"},
		{MalID: 2, Title: "Beta", Studios: "Toei Animation"},
		{MalID: 3, Title: "Gamma", StartSeason: "fall 1999", MediaType: "tv"},
		{MalID: 4, Title: "Delta", ListStatus: "on_hold"},
		{MalID: 5, Title: "Epsilon", AirStatus: "not_yet_aired"},
		{MalID: 6, Title: "Zeta", WatchedEps: 3}, // off-list but watching → "watching"
	}
	cases := []struct {
		needle string
		wantID int // the single matching item's MalID (0 = no match)
	}{
		{"adventure", 1},
		{"toei", 2},
		{"fall 1999", 3},
		{"on hold", 4},
		{"unaired", 5},
		{"watching", 6},
		{"alpha", 1}, // title matching still works
		{"nothing matches this", 0},
	}
	for _, c := range cases {
		m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
		m.filter.Status = "All"
		loadAnime(m, items)
		m.filter.FuzzyText = c.needle
		m.applyFilter()
		got := ids(m.view)
		if c.wantID == 0 && len(got) != 0 {
			t.Errorf("filter %q: view = %v, want no match", c.needle, got)
		}
		if c.wantID != 0 && (len(got) != 1 || got[0] != c.wantID) {
			t.Errorf("filter %q: view = %v, want [%d]", c.needle, got, c.wantID)
		}
	}
}

// TestAnimePickerFavoriteStudio: the preview marks favorite studios with a
// "(favorite)" suffix, and the filter's "favorite" needle matches only those
// items — including after the favorites land mid-session (favStudiosMsg
// re-applies the filter).
func TestAnimePickerFavoriteStudio(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "Alpha", Studios: "MAPPA, Studio Wit"},
		{MalID: 2, Title: "Beta", Studios: "Toei Animation"},
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	m.filter.Status = "All"
	loadAnime(m, items)
	m.width, m.height = 84, 30
	m.recomputeLayout()
	m.fixScroll()

	// Before the favorites arrive: no marker, no "favorite" match.
	if got := m.renderMetadata(); strings.Contains(got, "(favorite)") {
		t.Errorf("metadata marks a studio before favorites loaded:\n%s", got)
	}
	m.filter.FuzzyText = "favorite"
	m.applyFilter()
	if len(m.view) != 0 {
		t.Errorf("filter favorite before load: view = %v, want none", ids(m.view))
	}

	// The fetch lands (background cmd → msg): marker + filter match appear.
	m.Update(favStudiosMsg{studios: map[string]bool{"MAPPA": true}})
	if got := m.renderMetadata(); !strings.Contains(got, "MAPPA (favorite)") || strings.Contains(got, "Toei Animation (favorite)") {
		t.Errorf("metadata after favorites = missing per-studio (favorite) marker:\n%s", got)
	}
	if len(m.view) != 1 || m.view[0].MalID != 1 {
		t.Errorf("filter favorite after load: view = %v, want [1]", ids(m.view))
	}
	// Multi-studio items mark only the favorite studios.
	if got := m.renderMetadata(); !strings.Contains(got, "Studio Wit") {
		t.Errorf("multi-studio line lost the unmarked studio:\n%s", got)
	}
}

// TestAnimePickerFilterEnterAccepts: Enter in filter mode keeps the filter
// applied and returns to normal mode — it must NOT select/quit.
func TestAnimePickerFilterEnterAccepts(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "Alpha"},
		{MalID: 2, Title: "Gamma"},
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	m.filter.Status = "All"
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	m.Update(keyMsg('/'))
	m.Update(keyMsg('g'))
	if !m.filter.Filtering || len(m.view) != 1 {
		t.Fatalf("setup: want filter mode + 1 match, got Filtering=%v view=%d", m.filter.Filtering, len(m.view))
	}
	m.Update(enterMsg())
	if m.filter.Filtering {
		t.Errorf("after Enter: Filtering=true, want false (accept → normal mode)")
	}
	if m.filter.FuzzyText != "g" {
		t.Errorf("after Enter: FuzzyText=%q, want 'g' (kept)", m.filter.FuzzyText)
	}
	if len(m.view) != 1 {
		t.Errorf("after Enter: view=%d, want 1 (filter still applied)", len(m.view))
	}
	if m.result.Anime != nil {
		t.Errorf("after Enter: result.Anime set; Enter must not select")
	}
}

// TestAnimePickerFilterEscDiscards: Esc in filter mode discards the filter.
func TestAnimePickerFilterEscDiscards(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "Alpha"},
		{MalID: 2, Title: "Gamma"},
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	m.filter.Status = "All"
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	m.Update(keyMsg('/'))
	m.Update(keyMsg('g'))
	m.Update(escMsg())
	if m.filter.Filtering {
		t.Errorf("after Esc: Filtering=true, want false")
	}
	if m.filter.FuzzyText != "" {
		t.Errorf("after Esc: FuzzyText=%q, want '' (discarded)", m.filter.FuzzyText)
	}
	if len(m.view) != 2 {
		t.Errorf("after Esc: view=%d, want 2 (filter cleared)", len(m.view))
	}
}

// TestAnimePickerRemoveG verifies g/G are no-ops (not top/bottom jumps).
func TestAnimePickerRemoveG(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "A"}, {MalID: 2, Title: "B"}, {MalID: 3, Title: "C"}}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	m.filter.Status = "All" // navigation test, not status
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	m.Update(keyMsg('j'))
	m.Update(keyMsg('G'))
	if m.cursor != 1 {
		t.Errorf("after j then G, cursor = %v, want 1 (G must be a no-op)", m.cursor)
	}
	m.Update(keyMsg('g'))
	if m.cursor != 1 {
		t.Errorf("after g, cursor = %v, want 1 (g must be a no-op)", m.cursor)
	}
}

// TestAnimePickerCyclicNav: 'k' at the first item wraps to the last; 'j' at the
// last wraps to the first.
func TestAnimePickerCyclicNav(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "A"}, {MalID: 2, Title: "B"}, {MalID: 3, Title: "C"}}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	m.filter.Status = "All"
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	m.cursor = 0
	m.Update(keyMsg('k'))
	if m.cursor != 2 {
		t.Errorf("k at first: cursor = %v, want 2 (wrap to last)", m.cursor)
	}
	m.Update(keyMsg('j'))
	if m.cursor != 0 {
		t.Errorf("j at last: cursor = %v, want 0 (wrap to first)", m.cursor)
	}
}

// TestAnimePickerStatusFilter opens the status overlay, selects Completed, and
// checks the view is filtered to completed items.
func TestAnimePickerStatusFilter(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "Alpha", ListStatus: "watching"},
		{MalID: 2, Title: "Beta", ListStatus: "completed"},
		{MalID: 3, Title: "Gamma", ListStatus: "completed"},
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	// 't' opens the 8-item status overlay (cursor on the current "My List").
	m.Update(keyMsg('t'))
	if !m.overlay.active() || m.overlay.kind != animeOverlayStatus {
		t.Fatalf("t did not open status overlay")
	}
	overlaySelect(t, m, "Completed")
	m.Update(enterMsg())
	if m.filter.Status != "Completed" {
		t.Errorf("Status = %q, want Completed", m.filter.Status)
	}
	if len(m.view) != 2 {
		t.Errorf("view len = %v, want 2 (completed items)", len(m.view))
	}
	if m.overlay.active() {
		t.Errorf("overlay still active after Enter")
	}
}

// TestStatusFilterPredicates exercises the status-filter predicate directly.
func TestStatusFilterPredicates(t *testing.T) {
	cases := []struct {
		label, status string
		want          bool
	}{
		{"All", "watching", true},
		{"All", "", true},
		{"Not in My List", "", true},
		{"Not in My List", "watching", false},
		{"My List", "watching", true},
		{"My List", "", false},
		{"Watching", "watching", true},
		{"Watching", "completed", false},
		{"Completed", "completed", true},
		{"On-Hold", "on_hold", true},
		{"Plan to Watch", "plan_to_watch", true},
		{"Dropped", "dropped", true},
	}
	for _, c := range cases {
		if got := statusKeeps(c.label, c.status); got != c.want {
			t.Errorf("statusKeeps(%q,%q) = %v, want %v", c.label, c.status, got, c.want)
		}
	}
}

// TestAnimePickerSortOverlay verifies 's' opens a sort overlay and selecting
// Score applies it (no longer a cycle).
func TestAnimePickerSortOverlay(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "A"}}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	loadAnime(m, items)
	if m.filter.Sort != "updated" {
		t.Fatalf("default sort = %q, want updated", m.filter.Sort)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m.Update(keyMsg('s'))
	if !m.overlay.active() || m.overlay.kind != animeOverlaySort {
		t.Fatalf("s did not open sort overlay")
	}
	// Cursor on Updated; move down to Air Date, enter.
	m.Update(downMsg())
	m.Update(enterMsg())
	if m.filter.Sort != "airdate" {
		t.Errorf("Sort = %q, want airdate", m.filter.Sort)
	}
	if m.overlay.active() {
		t.Errorf("overlay still active after Enter")
	}
}

// TestAnimePickerPaletteFilterChangesRefreshCover: changing the sort or status
// filter via the `:` palette keeps the cursor INDEX but lands it on a different
// anime — the cover must follow (focusCmd runs loadCoverCmd and replaces
// m.coverText), not keep showing the previous anime's thumbnail. The 's'/'t'
// overlay paths already did this; the palette paths returned no cmd at all.
func TestAnimePickerPaletteFilterChangesRefreshCover(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "Beta"},
		{MalID: 2, Title: "Alpha"},
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	m.filter.Status = "All"
	loadAnime(m, items)
	m.width, m.height = 80, 30
	m.recomputeLayout()
	m.fixScroll()
	if m.view[m.cursor].MalID != 1 {
		t.Fatalf("setup: cursor row = %d, want 1 (input order)", m.view[m.cursor].MalID)
	}

	// eachMsg runs a cmd (unwrapping nested tea.BatchMsgs) and feeds each
	// resulting msg to fn.
	var eachMsg func(cmd tea.Cmd, fn func(tea.Msg))
	eachMsg = func(cmd tea.Cmd, fn func(tea.Msg)) {
		if cmd == nil {
			return
		}
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				eachMsg(c, fn)
			}
			return
		}
		fn(msg)
	}

	sawCoverMsg := false
	model, cmd := m.applyCommand("sort:title")
	m = model.(*animePicker)
	if m.view[m.cursor].MalID != 2 {
		t.Fatalf("after title sort, cursor row = %d, want 2 (Alpha)", m.view[m.cursor].MalID)
	}
	if cmd == nil {
		t.Fatal("palette sort returned no cmd — the cover can never refresh")
	}
	eachMsg(cmd, func(msg tea.Msg) {
		if _, ok := msg.(coverTextMsg); ok {
			sawCoverMsg = true
		}
	})
	if !sawCoverMsg {
		t.Error("palette sort ran no cover cmd — the previous anime's thumbnail would stay")
	}

	// The status-filter intent has the same requirement.
	sawCoverMsg = false
	model, cmd = m.applyCommand("statusfilter:All")
	m = model.(*animePicker)
	if cmd == nil {
		t.Fatal("palette statusfilter returned no cmd")
	}
	eachMsg(cmd, func(msg tea.Msg) {
		if _, ok := msg.(coverTextMsg); ok {
			sawCoverMsg = true
		}
	})
	if !sawCoverMsg {
		t.Error("palette statusfilter ran no cover cmd — the previous anime's thumbnail would stay")
	}
}

// TestAnimePickerSearchDefaultSort verifies search mode (query != "") defaults to
// "relevance" (preserve MAL's search ranking), while browse defaults to "updated".
func TestAnimePickerSearchDefaultSort(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "A"}}
	sm := newAnimePicker(SourceSeason, "frieren", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	if sm.filter.Sort != "relevance" {
		t.Errorf("search default sort = %q, want relevance", sm.filter.Sort)
	}
	bm := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	if bm.filter.Sort != "updated" {
		t.Errorf("browse default sort = %q, want updated", bm.filter.Sort)
	}
}

// TestSortAnimesRelevance verifies "relevance" preserves the input order (no
// re-sort), so MAL's search ranking is kept.
func TestSortAnimesRelevance(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Members: 100},
		{MalID: 2, Members: 5},
		{MalID: 3, Members: 50},
	}
	got := sortAnimes(items, "relevance")
	for i := range items {
		if got[i].MalID != items[i].MalID {
			t.Errorf("relevance sort reordered items; want input order preserved")
		}
	}
}

// TestAnimePickerStatusOptionsBySource verifies My List offers 6 status options
// (no Not in My List / My List) while Season and Search offer 8.
func TestAnimePickerStatusOptionsBySource(t *testing.T) {
	listM := newAnimePicker(SourceList, "", animeLoadAll([]mal.Item{{}}), nil, nil, nil, nil, nil, false)
	if n := len(listM.statusOptions()); n != 6 {
		t.Errorf("My List status options = %v, want 6", n)
	}
	seasonM := newAnimePicker(SourceSeason, "", animeLoadAll([]mal.Item{{}}), nil, nil, nil, nil, nil, false)
	if n := len(seasonM.statusOptions()); n != 8 {
		t.Errorf("Season status options = %v, want 8", n)
	}
	searchM := newAnimePicker(SourceSeason, "x", animeLoadAll([]mal.Item{{}}), nil, nil, nil, nil, nil, false)
	if n := len(searchM.statusOptions()); n != 8 {
		t.Errorf("Search status options = %v, want 8", n)
	}
}

// TestAnimePickerSeasonDisabledInMyList verifies 'e' is a no-op in My List
// (season filter is forced to All there).
func TestAnimePickerSeasonDisabledInMyList(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "A"}}
	m := newAnimePicker(SourceList, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m.Update(keyMsg('e'))
	if m.overlay.active() {
		t.Errorf("'e' opened a season overlay in My List (should be disabled)")
	}
	if m.season != mal.SeasonAll {
		t.Errorf("My List season = %q, want All", m.season)
	}
}

func TestAnimeBrowseViews(t *testing.T) {
	m := newAnimePickerForTest()
	m.provider = "hianime"
	m.filter.Sort, m.filter.FuzzyText = "score", "alpha"
	loadAnime(m, nil)

	_, cmd := m.Update(keyMsg('v'))
	if cmd == nil || !m.loading {
		t.Fatal("v should reload the other anime view")
	}
	loaded := cmd().(itemsLoadedMsg)
	if loaded.source != SourceList || loaded.season != mal.SeasonAll || m.filter.Status != "All" {
		t.Fatalf("v: loaded %+v, status %q; want My List across all seasons", loaded, m.filter.Status)
	}
	m.Update(loaded)
	t.Cleanup(m.cover.Cleanup)
	if got := m.View(); !strings.Contains(got, "view:My List") || !strings.Contains(got, "v view") {
		t.Fatalf("My List view or shortcut not labeled:\n%s", got)
	}
	m.Update(keyMsg(':'))
	for _, r := range "view season" {
		m.Update(keyMsg(r))
	}
	_, cmd = m.Update(enterMsg())
	if cmd == nil {
		t.Fatal(": View → Season should reload the season view")
	}
	loaded = cmd().(itemsLoadedMsg)
	if loaded.source != SourceSeason || loaded.season != m.currentLabel || m.filter.Status != "My List" {
		t.Fatalf("palette: loaded %+v, status %q; want Season with its default status", loaded, m.filter.Status)
	}
	if m.filter.Sort != "score" || m.filter.FuzzyText != "alpha" || m.provider != "hianime" || *m.result != (Result{}) {
		t.Fatalf("a local view change lost filters or switched sources: %+v, %+v", m.filter, *m.result)
	}
}

// Changing media source must leave the anime list, release filters, and provider
// untouched, whether the request comes from Tab or from a palette selection.
func TestAnimeAndReleaseMediaSources(t *testing.T) {
	for _, via := range []string{"Tab", "palette"} {
		browse := newAnimePickerForTest()
		search := newAnimePicker(SourceList, "alpha", nil, nil, nil, nil, nil, nil, false)
		releases := newReleasePicker(&mal.Item{Title: "Alpha", TotalEps: 12}, "Fansubs", "1080p", "newest", nil, false, nil, nil, nil, 7, false)
		browse.provider, search.provider, releases.provider = "hianime", "hianime", "hianime"
		for _, tc := range []struct {
			view    string
			picker  tea.Model
			palette *Palette
			result  *Result
		}{
			{"Season", browse, &browse.palette, browse.result},
			{"Search", search, &search.palette, search.result},
			{"Releases", releases, &releases.palette, releases.result},
		} {
			t.Run(tc.view+"/"+via, func(t *testing.T) {
				tc.picker.Update(tea.WindowSizeMsg{Width: 90, Height: 24})
				out := tc.picker.View()
				for _, label := range []string{"Source: Anime", "view:" + tc.view, "Provider: hianime.fm", "Tab source"} {
					if !strings.Contains(out, label) {
						t.Errorf("screen missing %q:\n%s", label, out)
					}
				}
				tc.picker.Update(keyMsg(':'))
				sources, views := map[string]string{}, map[string]string{}
				for _, c := range tc.palette.all {
					switch c.Category {
					case "Source":
						sources[c.Intent] = c.Title
					case "View":
						views[c.Intent] = c.Title
					case "Catalog":
						t.Fatalf("obsolete catalog in palette: %+v", c)
					}
				}
				if len(sources) != 2 || sources["source:anime"] != "● Anime" || sources["source:movies"] != "Movies & TV" {
					t.Fatalf("unexpected media source commands: %v", sources)
				}
				if tc.view == "Season" {
					if len(views) != 2 || views["view:mylist"] != "My List" || views["view:season"] != "● Season" {
						t.Fatalf("unexpected browse views: %v", views)
					}
				} else if len(views) != 0 {
					t.Fatalf("browse views should not appear here: %v", views)
				}
				for _, r := range "source anime" {
					tc.picker.Update(keyMsg(r))
				}
				_, cmd := tc.picker.Update(enterMsg())
				if cmd != nil || *tc.result != (Result{}) || tc.palette.Active() || tc.palette.Selected().Intent != "source:anime" {
					t.Fatalf("selecting the active source was not a no-op: %+v", tc.result)
				}
				key := tabMsg()
				if via == "palette" {
					tc.picker.Update(keyMsg(':'))
					for _, r := range "source movies" {
						tc.picker.Update(keyMsg(r))
					}
					key = enterMsg()
				}
				_, cmd = tc.picker.Update(key)
				if cmd == nil || *tc.result != (Result{MediaSwitch: MediaMovies}) {
					t.Fatalf("want a media switch only; got %+v", tc.result)
				}
			})
		}
		if browse.source != SourceSeason || search.query != "alpha" || releases.filter.Episode != 7 || releases.filter.Group != "Fansubs" || releases.filter.Quality != "1080p" {
			t.Error("changing media altered the anime browsing context")
		}
	}
}

func TestSourceShortcutsRespectInputContext(t *testing.T) {
	a := newAnimePickerForTest()
	r := newReleasePicker(nil, "", "", "newest", nil, true, nil, nil, nil, 0, false)
	for _, tc := range []struct {
		name       string
		picker     tea.Model
		wantFuzzy  string // in the anime filter, Tab is an existing shortcut for a space
		overlayKey rune
		active     func() bool
		fuzzy      *string
		palette    *Palette
		result     *Result
	}{
		{"Anime", a, " v:", 't', a.overlay.active, &a.filter.FuzzyText, &a.palette, a.result},
		{"Releases", r, "v:", 'g', r.overlay.active, &r.filter.FuzzyText, &r.palette, r.result},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, open := range []rune{'/', tc.overlayKey, ':'} {
				tc.picker.Update(keyMsg(open))
				for _, key := range []tea.KeyMsg{tabMsg(), keyMsg('v'), keyMsg(':')} {
					tc.picker.Update(key)
					if *tc.result != (Result{}) || a.source != SourceSeason {
						t.Fatalf("%v escaped %q input mode", key, open)
					}
				}
				switch open {
				case '/':
					if *tc.fuzzy != tc.wantFuzzy || tc.palette.Active() {
						t.Errorf("filter did not capture input: %q", *tc.fuzzy)
					}
				case ':':
					if !tc.palette.Active() || string(tc.palette.input) != "v:" {
						t.Errorf("palette did not capture input: %q", tc.palette.input)
					}
				default:
					if !tc.active() || tc.palette.Active() {
						t.Error("shortcut escaped the active overlay")
					}
				}
				tc.picker.Update(escMsg())
			}
		})
	}
}

// TestSeasonSourceSwitch verifies selecting "Later" in the Season source sets the
// season and triggers a load that calls the loader with season "Later".
func TestSeasonSourceSwitch(t *testing.T) {
	var seasons []string
	items := []mal.Item{{MalID: 1, Title: "A"}}
	load := func(_ AnimeSource, _ string, season string) ([]mal.Item, error) {
		seasons = append(seasons, season)
		return items, nil
	}
	m := newAnimePicker(SourceSeason, "", load, nil, nil, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	// Open season overlay (cursor on current season), jump to "Later" (index 0).
	m.Update(keyMsg('e'))
	if !m.overlay.active() || m.overlay.kind != animeOverlaySeason {
		t.Fatalf("e did not open season overlay")
	}
	m.Update(homeMsg())
	_, cmd := m.Update(enterMsg())
	if m.season != mal.SeasonLater {
		t.Errorf("season = %q, want Later", m.season)
	}
	if cmd == nil {
		t.Fatal("expected a load cmd after switching season")
	}
	msg := cmd()
	if len(seasons) == 0 || seasons[len(seasons)-1] != mal.SeasonLater {
		t.Errorf("loader seasons = %v, want last %q", seasons, mal.SeasonLater)
	}
	if _, ok := msg.(itemsLoadedMsg); !ok {
		t.Fatalf("load cmd returned %T, want itemsLoadedMsg", msg)
	}
}

// TestSeasonOverlayOpensImmediatelyAndSwapsArchive: pressing 'e' must open the
// season overlay AT ONCE from the offline fallback list — the Jikan fetch used
// to run synchronously inside the key handler, and a rate-limited/hung Jikan
// response (the request had no timeout) froze the whole TUI. The background
// fetch's arrival swaps the archive in without moving the cursor off its
// label, a failed fetch leaves the fallback in place, and once loaded no
// further fetch is dispatched.
func TestSeasonOverlayOpensImmediatelyAndSwapsArchive(t *testing.T) {
	m := newAnimePickerForTest() // Season source, sized

	_, cmd := m.Update(keyMsg('e'))
	if !m.overlay.active() || m.overlay.kind != animeOverlaySeason {
		t.Fatalf("'e' did not open the season overlay")
	}
	if len(m.overlay.items) < 10 || m.overlay.items[0] != mal.SeasonLater {
		t.Fatalf("overlay opened with %d items (first %q), want the instant fallback list",
			len(m.overlay.items), m.overlay.items[0])
	}
	if cmd == nil {
		t.Fatal("no background archive fetch dispatched alongside the open")
	}

	// A fetch landing swaps the list in, keeping the cursor's label selected.
	m.overlay.cursor = 2
	sel := m.overlay.selected()
	archive := append([]string{"Winter 2027", "Fall 2026"}, recentSeasonLabels(m.currentYear, m.currentSeason, 8)...)
	m.Update(seasonArchiveMsg{labels: archive})
	if !sliceContains(m.overlay.items, "Winter 2027") {
		t.Fatalf("archive landing did not swap the overlay list: %v", m.overlay.items[:5])
	}
	if m.overlay.selected() != sel {
		t.Errorf("cursor moved off %q during the swap (now on %q)", sel, m.overlay.selected())
	}

	// Archive loaded: a re-open serves it with no new fetch.
	m.overlay.close()
	_, cmd = m.Update(keyMsg('e'))
	if cmd != nil {
		t.Error("archive already loaded — 'e' dispatched another fetch")
	}
	if !sliceContains(m.overlay.items, "Winter 2027") {
		t.Error("re-open lost the loaded archive")
	}

	// A failed fetch (nil labels) leaves the fallback list in place.
	m2 := newAnimePickerForTest()
	m2.Update(keyMsg('e'))
	before := len(m2.overlay.items)
	m2.Update(seasonArchiveMsg{})
	if len(m2.overlay.items) != before || !m2.overlay.active() {
		t.Errorf("failed fetch disturbed the overlay: %d items, active=%v", len(m2.overlay.items), m2.overlay.active())
	}
}

// TestSeasonArchiveWindow verifies the browse season list windows the Jikan
// archive to ~12 years back, keeping the real future and the current season.
func TestSeasonArchiveWindow(t *testing.T) {
	m := &animePicker{
		currentYear:   2026,
		seasonArchive: []string{"Winter 2027", "Fall 2026", "Summer 2026", "Winter 2014", "Fall 2013"},
	}
	got := m.seasonArchiveItems()
	if !sliceContains(got, "Winter 2027") {
		t.Errorf("missing future Winter 2027: %v", got)
	}
	if !sliceContains(got, "Summer 2026") {
		t.Errorf("missing current Summer 2026: %v", got)
	}
	if sliceContains(got, "Fall 2013") {
		t.Errorf("Fall 2013 should be excluded (< 2014): %v", got)
	}
}

// TestAnimePickerViewHeightWithLongFilter: the pane title line ("Anime (N)
// filter: …▏") is rendered inside a Width() box, and lipgloss WRAPS over-wide
// content — growing the pane past the terminal height and scrolling the header
// off the top. A filter text longer than the pane is wide must be clipped, not
// wrapped (the "header hidden while filtering for One Piece" bug).
func TestAnimePickerViewHeightWithLongFilter(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "One Piece", TotalEps: 0, WatchedEps: 1178, AirStatus: "currently_airing",
			ListStatus: "watching", MeanScore: 8.72, Genres: "Action, Adventure, Fantasy",
			Studios: "Toei Animation", StartSeason: "fall 1999", MediaType: "tv", Members: 5100000, CoverURL: "u"},
	}
	for _, sz := range [][2]int{{100, 30}, {84, 30}, {80, 24}} {
		m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
		m.filter.Status = "All"
		loadAnime(m, items)
		m.width, m.height = sz[0], sz[1]
		m.recomputeLayout()
		m.fixScroll()
		m.coverText = strings.Repeat("█\n", m.coverRows-1) + "█"
		m.filter.Filtering = true
		m.filter.FuzzyText = "one piece episode of nami kanketsu-hen" // longer than the pane is wide
		m.applyFilter()
		if got := len(strings.Split(m.View(), "\n")); got > sz[1] {
			t.Errorf("size %dx%d with a long filter: View = %d lines, want <= %d (header would be pushed off)", sz[0], sz[1], got, sz[1])
		}
	}
}

// TestAnimePickerViewHeightWithAiredCount: once an airing anime's count lands
// (the prefetch completing), the metadata progress line grows — "ep 1178/1179/?
// [airing] Watching" — and must not exceed the preview pane's content width:
// lipgloss wraps an over-wide line inside the pane's Width() box, the pane
// grows a line, and the header is pushed off the top of the screen. This is the
// "header hidden on One Piece right after the progress bar finished" bug (the
// count arriving is what tripped it; with "?" it still fit).
func TestAnimePickerViewHeightWithAiredCount(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "One Piece", TotalEps: 0, WatchedEps: 1178, AirStatus: "currently_airing",
			ListStatus: "watching", MeanScore: 8.72, Genres: "Action, Adventure, Fantasy",
			Studios: "Toei Animation", StartSeason: "fall 1999", MediaType: "tv", Members: 5100000, CoverURL: "u"},
	}
	for _, sz := range [][2]int{{100, 30}, {96, 30}, {92, 30}, {88, 30}, {84, 30}, {80, 24}} {
		m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
		m.filter.Status = "All"
		loadAnime(m, items)
		m.width, m.height = sz[0], sz[1]
		m.recomputeLayout()
		m.fixScroll()
		m.coverText = strings.Repeat("█\n", m.coverRows-1) + "█"
		m.aired.Record(1, 1179) // the prefetch's result for One Piece
		if got := len(strings.Split(m.View(), "\n")); got > sz[1] {
			t.Errorf("size %dx%d with aired count cached: View = %d lines, want <= %d (header would be pushed off)", sz[0], sz[1], got, sz[1])
		}
	}
}

// TestClipANSI: the metadata width-guard clips by visible cells (wide runes
// count as 2) and copies ANSI escapes through so styles survive the cut.
func TestClipANSI(t *testing.T) {
	plain := "ep 1178/1179/?  [airing]"
	if got := clipANSI(plain, 10); got != "ep 1178/11" {
		t.Errorf("clipANSI(plain, 10) = %q, want first 10 cells", got)
	}
	styled := "\x1b[36mep 1178/1179/?\x1b[0m  Watching"
	got := clipANSI(styled, 14)
	if want := "\x1b[36mep 1178/1179/?\x1b[0m"; got != want {
		t.Errorf("clipANSI(styled, 14) = %q, want %q (escape kept, cut at 14 cells)", got, want)
	}
	if w := lipgloss.Width(got); w > 14 {
		t.Errorf("clipped line is %d cells wide, want <= 14", w)
	}
	if got := clipANSI("日本語タイトル", 6); got != "日本語" {
		t.Errorf("clipANSI(cjk, 6) = %q, want 日本語 (3 wide runes = 6 cells)", got)
	}
	if got := clipANSI("anything", 0); got != "" {
		t.Errorf("clipANSI(s, 0) = %q, want empty", got)
	}
	// Multi-line entries (appendBadge puts the badge on its own line): each
	// visual line gets the FULL width budget — the badge must not be clipped by
	// whatever the first line consumed.
	badge := "\x1b[46;30;1m Watching \x1b[0m"
	multiline := clipANSI("ep 1179/1179/?  [airing]\n"+badge, 24)
	if want := "ep 1179/1179/?  [airing]\n" + badge; multiline != want {
		t.Errorf("clipANSI(badge on own line, 24) = %q, want %q (per-line budget)", multiline, want)
	}
}

// TestWrapTwoLines: preview titles cap at two lines, the second ending with an
// ellipsis when the title is longer; titles that already fit in two lines (or
// one) pass through unchanged.
func TestWrapTwoLines(t *testing.T) {
	long := "Honzuki no Gekokujou: Shisho ni Naru Tame ni wa Shudan wo Erandeiraremasen - Ryoushu no Youjo"
	got := wrapTwoLines(long, 32)
	lines := strings.Split(got, "\n")
	if len(lines) != 2 {
		t.Fatalf("wrapTwoLines(long, 32) = %d lines, want 2: %q", len(lines), got)
	}
	if !strings.HasSuffix(lines[1], "…") {
		t.Errorf("second line = %q, want it to end with …", lines[1])
	}
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w > 32 {
			t.Errorf("line %d is %d cells wide, want <= 32", i, w)
		}
	}
	if got := wrapTwoLines("One Piece", 32); got != "One Piece" {
		t.Errorf("one-line title: wrapTwoLines = %q, want unchanged", got)
	}
	exactlyTwo := "AAA BBB CCC DDD EEE FFF GGG HHH"
	if got := wrapTwoLines(exactlyTwo, 18); got != wrap(exactlyTwo, 18) {
		t.Errorf("two-line title: wrapTwoLines = %q, want the plain wrap %q", got, wrap(exactlyTwo, 18))
	}
}

// TestAnimePickerListFixedHeight verifies a long list doesn't overflow the
// terminal (the header-hidden regression).
func TestAnimePickerListFixedHeight(t *testing.T) {
	items := make([]mal.Item, 50)
	for i := range items {
		items[i] = mal.Item{MalID: i + 1, Title: fmt.Sprintf("Anime %d", i+1)}
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	out := m.View()
	lines := strings.Split(out, "\n")
	if len(lines) > 20 {
		t.Errorf("View rendered %d lines, want <= 20 (terminal height)", len(lines))
	}
}

// TestAnimePickerSetStatus verifies Space → actions menu → confirm → apply: the
// setter is called with the right StatusAction, the item updates, and Esc at the
// confirm cancels.
func TestAnimePickerSetStatus(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "Alpha", ListStatus: "watching", WatchedEps: 3},
	}
	var got StatusAction
	var gotID, gotWatched int
	apply := func(malID, watched int, act StatusAction) bool {
		gotID, gotWatched, got = malID, watched, act
		return true
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), apply, nil, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	// Space opens the top-level group menu; "Set Status" expands to the status
	// sub-menu (current status "watching" hidden there).
	m.Update(spaceMsg())
	if !m.overlay.active() || m.overlay.kind != animeOverlayActions {
		t.Fatalf("Space did not open actions menu")
	}
	overlaySelect(t, m, "Set Status")
	m.Update(enterMsg())
	if m.overlay.kind != animeOverlayStatusMenu {
		t.Fatalf("Set Status did not open the status sub-menu (kind=%v)", m.overlay.kind)
	}
	if sliceContains(m.overlay.items, "Set Watching") {
		t.Errorf("sub-menu should hide the current-status option; got %v", m.overlay.items)
	}
	overlaySelect(t, m, "Set Completed")
	m.Update(enterMsg())
	if m.overlay.kind != animeOverlayConfirm {
		t.Fatalf("Enter did not open confirm modal (kind=%v)", m.overlay.kind)
	}
	// 'y' applies via a background cmd; execute it and feed the result back.
	_, cmd := m.Update(keyMsg('y'))
	if cmd == nil {
		t.Fatal("no apply cmd returned after confirm")
	}
	m.Update(cmd())
	if got.Status != "completed" || got.Remove {
		t.Errorf("applyStatus got = %+v, want completed", got)
	}
	if gotID != 1 || gotWatched != 3 {
		t.Errorf("applyStatus got malID=%d watched=%d, want 1/3", gotID, gotWatched)
	}
	if m.overlay.active() {
		t.Errorf("overlay still active after apply")
	}
	if m.items[0].ListStatus != "completed" {
		t.Errorf("item ListStatus = %q, want completed", m.items[0].ListStatus)
	}
}

// TestAnimePickerSetCompletedSetsWatchedTotal: marking Completed sends watched =
// total episodes to MAL (not the current partial count) and reflects it locally.
func TestAnimePickerSetCompletedSetsWatchedTotal(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "Alpha", ListStatus: "watching", WatchedEps: 11, TotalEps: 12},
	}
	var gotWatched int
	apply := func(malID, watched int, act StatusAction) bool {
		gotWatched = watched
		return true
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), apply, nil, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	m.Update(spaceMsg())
	overlaySelect(t, m, "Set Status")
	m.Update(enterMsg())
	overlaySelect(t, m, "Set Completed")
	m.Update(enterMsg()) // → confirm
	_, cmd := m.Update(keyMsg('y'))
	if cmd == nil {
		t.Fatal("no apply cmd returned after confirm")
	}
	m.Update(cmd())

	if gotWatched != 12 {
		t.Errorf("applyStatus got watched = %v, want 12 (total) for completed", gotWatched)
	}
	if m.items[0].WatchedEps != 12 {
		t.Errorf("local WatchedEps = %v, want 12 (reflected)", m.items[0].WatchedEps)
	}
	if m.items[0].ListStatus != "completed" {
		t.Errorf("ListStatus = %q, want completed", m.items[0].ListStatus)
	}
}

// TestAnimePickerSetStatusEscCancels verifies Esc at the confirm modal does not
// apply the action.
func TestAnimePickerSetStatusEscCancels(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "Alpha", ListStatus: "watching"}}
	called := false
	apply := func(int, int, StatusAction) bool { called = true; return true }
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), apply, nil, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	m.Update(spaceMsg())
	overlaySelect(t, m, "Set Status")
	m.Update(enterMsg()) // → status sub-menu
	overlaySelect(t, m, "Set Completed")
	m.Update(enterMsg()) // → confirm
	m.Update(escMsg())
	if called {
		t.Errorf("applyStatus was called after Esc at confirm")
	}
	if m.overlay.active() {
		t.Errorf("overlay still active after Esc")
	}
	if m.items[0].ListStatus != "watching" {
		t.Errorf("ListStatus changed after cancelled action: %q", m.items[0].ListStatus)
	}
}

// TestAnimePickerSubMenuEscBacks verifies Esc in a sub-menu (Set Status / Set
// Score) returns to the group menu, not out to the list.
func TestAnimePickerSubMenuEscBacks(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "Alpha", ListStatus: "watching"}}
	apply := func(int, int, StatusAction) bool { return false }
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), apply, nil, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	m.Update(spaceMsg())
	overlaySelect(t, m, "Set Status")
	m.Update(enterMsg())
	if m.overlay.kind != animeOverlayStatusMenu {
		t.Fatalf("Set Status did not open sub-menu (kind=%v)", m.overlay.kind)
	}
	m.Update(escMsg())
	if m.overlay.kind != animeOverlayActions {
		t.Errorf("Esc in status sub-menu: kind=%v, want animeOverlayActions (group menu)", m.overlay.kind)
	}

	// Score picker Esc also returns to the group menu.
	overlaySelect(t, m, "Set Score")
	m.Update(enterMsg())
	if m.overlay.kind != animeOverlayScore {
		t.Fatalf("Set Score did not open picker (kind=%v)", m.overlay.kind)
	}
	m.Update(escMsg())
	if m.overlay.kind != animeOverlayActions {
		t.Errorf("Esc in score picker: kind=%v, want animeOverlayActions (group menu)", m.overlay.kind)
	}
}

// TestAnimePickerRemoveFromList verifies Remove: in My List the item is dropped;
// in Season its ListStatus clears.
func TestAnimePickerRemoveFromList(t *testing.T) {
	apply := func(int, int, StatusAction) bool { return true }

	// My List source: item is dropped from the cached set.
	listItems := []mal.Item{{MalID: 1, Title: "Alpha", ListStatus: "watching"}}
	lm := newAnimePicker(SourceList, "", animeLoadAll(listItems), apply, nil, nil, nil, nil, false)
	loadAnime(lm, listItems)
	lm.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	lm.Update(spaceMsg())
	overlaySelect(t, lm, "Remove from My List")
	lm.Update(enterMsg())
	_, cmd := lm.Update(keyMsg('y'))
	if cmd != nil {
		lm.Update(cmd())
	}
	if len(lm.items) != 0 {
		t.Errorf("My List: items len = %v after remove, want 0", len(lm.items))
	}

	// Season source: ListStatus clears (item stays, now Not in My List).
	seasonItems := []mal.Item{{MalID: 1, Title: "Alpha", ListStatus: "watching"}}
	sm := newAnimePicker(SourceSeason, "", animeLoadAll(seasonItems), apply, nil, nil, nil, nil, false)
	loadAnime(sm, seasonItems)
	sm.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	sm.Update(spaceMsg())
	overlaySelect(t, sm, "Remove from My List")
	sm.Update(enterMsg())
	_, scmd := sm.Update(keyMsg('y'))
	if scmd != nil {
		sm.Update(scmd())
	}
	if len(sm.items) != 1 {
		t.Errorf("Season: items len = %v after remove, want 1 (cleared, not dropped)", len(sm.items))
	}
	if sm.items[0].ListStatus != "" {
		t.Errorf("Season: ListStatus = %q after remove, want empty", sm.items[0].ListStatus)
	}
}

// TestAnimePickerStatusActionKeepsCursor verifies a status action (set/remove)
// holds the cursor at its index instead of snapping to the top: the acted-on
// item re-sorts away (set status bumps UpdatedAt to now, mirroring MAL, so it
// jumps to the top under the default "updated" sort; remove drops it or sinks
// it to the bottom) and the cursor lands on the row that shifted into its
// slot, clamped to the end when that slot no longer exists.
func TestAnimePickerStatusActionKeepsCursor(t *testing.T) {
	at := func(day int) time.Time { return time.Date(2026, 7, day, 0, 0, 0, 0, time.UTC) }
	list := func() []mal.Item {
		return []mal.Item{
			{MalID: 1, Title: "Alpha", ListStatus: "watching", UpdatedAt: at(1)},
			{MalID: 2, Title: "Beta", ListStatus: "watching", UpdatedAt: at(2)},
			{MalID: 3, Title: "Gamma", ListStatus: "watching", UpdatedAt: at(3)},
		}
	}
	// picker loads list() with the "updated" sort: view order is Gamma, Beta, Alpha.
	picker := func(source AnimeSource, status string) *animePicker {
		items := list()
		m := newAnimePicker(source, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
		m.filter.Status = status
		loadAnime(m, items)
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
		return m
	}

	// My List, remove the item under the cursor (Beta at index 1): cursor
	// stays at 1, now on Alpha.
	m := picker(SourceList, "All")
	m.cursor = 1
	m.applyStatusApplied(statusAppliedMsg{malID: 2, act: StatusAction{Remove: true}, applied: true})
	if len(m.view) != 2 || m.view[m.cursor].MalID != 1 {
		t.Errorf("remove mid-list: cursor=%d view=%v, want cursor on Alpha (1)", m.cursor, ids(m.view))
	}

	// My List, remove the last visible row (Alpha at index 2): the slot is
	// gone, cursor clamps to the new last row.
	m = picker(SourceList, "All")
	m.cursor = 2
	m.applyStatusApplied(statusAppliedMsg{malID: 1, act: StatusAction{Remove: true}, applied: true})
	if len(m.view) != 2 || m.cursor != len(m.view)-1 || m.view[m.cursor].MalID != 2 {
		t.Errorf("remove last: cursor=%d view=%v, want cursor on Beta (2)", m.cursor, ids(m.view))
	}

	// My List, remove the only item: empty view, cursor 0.
	single := list()[:1]
	m = newAnimePicker(SourceList, "", animeLoadAll(single), nil, nil, nil, nil, nil, false)
	loadAnime(m, single)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m.applyStatusApplied(statusAppliedMsg{malID: 1, act: StatusAction{Remove: true}, applied: true})
	if len(m.view) != 0 || m.cursor != 0 {
		t.Errorf("remove only: view len=%d cursor=%d, want 0/0", len(m.view), m.cursor)
	}

	// Season, remove: the item stays but is now off-list — UpdatedAt zeroes
	// (as on a reload) so it sinks to the bottom under the "updated" sort;
	// cursor holds index 1, now on Alpha.
	m = picker(SourceSeason, "All")
	m.cursor = 1
	m.applyStatusApplied(statusAppliedMsg{malID: 2, act: StatusAction{Remove: true}, applied: true})
	if got := ids(m.view); len(got) != 3 || got[2] != 2 || m.view[m.cursor].MalID != 1 {
		t.Errorf("remove in season: cursor=%d view=%v, want Beta sunk to bottom and cursor on Alpha (1)", m.cursor, got)
	}

	// Set status under a Watching filter: the item leaves the view, cursor
	// holds its slot on the row behind it.
	m = picker(SourceSeason, "Watching")
	m.cursor = 1
	m.applyStatusApplied(statusAppliedMsg{malID: 2, act: StatusAction{Status: "completed"}, applied: true})
	if len(m.view) != 2 || m.view[m.cursor].MalID != 1 {
		t.Errorf("set status under filter: cursor=%d view=%v, want cursor on Alpha (1)", m.cursor, ids(m.view))
	}

	// Set status, no filter: UpdatedAt bumps to now so the item jumps to the
	// top (as a reload would show); the cursor holds index 1, now on Gamma —
	// it does NOT follow the item.
	m = picker(SourceSeason, "All")
	m.cursor = 1
	m.applyStatusApplied(statusAppliedMsg{malID: 2, act: StatusAction{Status: "on_hold"}, applied: true})
	if got := ids(m.view); got[0] != 2 || m.view[m.cursor].MalID != 3 {
		t.Errorf("set status no filter: cursor=%d view=%v, want Beta jumped to top and cursor on Gamma (3)", m.cursor, got)
	}
	for _, it := range m.items {
		if it.MalID == 2 && !it.UpdatedAt.After(at(3)) {
			t.Errorf("set status: Beta UpdatedAt = %v, want bumped past the newest fixed stamp", it.UpdatedAt)
		}
	}
}

// ids returns the MAL ids of items in order (test failure output helper).
func ids(items []mal.Item) []int {
	out := make([]int, len(items))
	for i, it := range items {
		out[i] = it.MalID
	}
	return out
}

// TestAnimePickerActionsNoMalID verifies Space is a no-op without a MAL id
// (AnimeTosho fallback items) or without an injected writer.
func TestAnimePickerActionsNoMalID(t *testing.T) {
	apply := func(int, int, StatusAction) bool { return true }

	// MalID == 0 → no menu.
	noID := []mal.Item{{MalID: 0, Title: "Animetosho hit"}}
	m := newAnimePicker(SourceSeason, "x", animeLoadAll(noID), apply, nil, nil, nil, nil, false)
	loadAnime(m, noID)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m.Update(spaceMsg())
	if m.overlay.active() {
		t.Errorf("Space opened actions menu for an item with MalID==0")
	}

	// nil applyStatus → no menu even with a MAL id.
	hasID := []mal.Item{{MalID: 5, Title: "MAL hit"}}
	m2 := newAnimePicker(SourceSeason, "", animeLoadAll(hasID), nil, nil, nil, nil, nil, false)
	loadAnime(m2, hasID)
	m2.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m2.Update(spaceMsg())
	if m2.overlay.active() {
		t.Errorf("Space opened actions menu with nil applyStatus")
	}
}

// TestActionGroups verifies the grouped actions menu: the top menu offers Set
// Status always (+ Set Score / Remove when on the list); the Set Status sub-menu
// drops the current status.
func TestActionGroups(t *testing.T) {
	// On-list item: top menu has all three.
	onList := actionGroupLabels("watching")
	if !sliceContains(onList, "Set Status") || !sliceContains(onList, "Set Score") || !sliceContains(onList, "Remove from My List") {
		t.Errorf("on-list top menu = %v, want all three groups", onList)
	}
	// Off-list item: top menu is Set Status + Open Web.
	off := actionGroupLabels("")
	if len(off) != 2 || off[0] != "Set Status" || off[1] != "Open Web" {
		t.Errorf("off-list top menu = %v, want [Set Status Open Web]", off)
	}
	// Status sub-menu drops the current status.
	watching := statusActionLabels("watching")
	if sliceContains(watching, "Set Watching") {
		t.Errorf("watching sub-menu should hide Set Watching: %v", watching)
	}
	if len(watching) != 4 {
		t.Errorf("watching sub-menu = %v options, want 4: %v", len(watching), watching)
	}
	all := statusActionLabels("")
	if len(all) != 5 {
		t.Errorf("off-list status sub-menu = %v options, want 5: %v", len(all), all)
	}
}

// TestAnimePickerDefaultStatus verifies the status filter default is "My List"
// for the Season source and "All" elsewhere.
func TestAnimePickerDefaultStatus(t *testing.T) {
	season := newAnimePicker(SourceSeason, "", animeLoadAll([]mal.Item{{}}), nil, nil, nil, nil, nil, false)
	if season.filter.Status != "My List" {
		t.Errorf("Season default status = %q, want My List", season.filter.Status)
	}
	list := newAnimePicker(SourceList, "", animeLoadAll([]mal.Item{{}}), nil, nil, nil, nil, nil, false)
	if list.filter.Status != "All" {
		t.Errorf("My List default status = %q, want All", list.filter.Status)
	}
	search := newAnimePicker(SourceSeason, "x", animeLoadAll([]mal.Item{{}}), nil, nil, nil, nil, nil, false)
	if search.filter.Status != "All" {
		t.Errorf("Search default status = %q, want All", search.filter.Status)
	}
}

// TestAnimePickerSetScore verifies Space → Set Score → picker → apply: the score
// is set on MAL (via the injected fn) and on the local item; "Remove Score" → 0.
func TestAnimePickerSetScore(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "Alpha", ListStatus: "watching", Score: 0}}
	var gotMalID, gotScore int
	applyScore := func(malID, score int) bool { gotMalID, gotScore = malID, score; return true }
	applyStatus := func(int, int, StatusAction) bool { return false } // dummy; this test exercises score
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), applyStatus, applyScore, nil, nil, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})

	m.Update(spaceMsg())
	if !sliceContains(m.overlay.items, "Set Score") {
		t.Fatalf("on-list item should offer Set Score: %v", m.overlay.items)
	}
	overlaySelect(t, m, "Set Score")
	m.Update(enterMsg())
	if m.overlay.kind != animeOverlayScore {
		t.Fatalf("Set Score did not open score overlay (kind=%v)", m.overlay.kind)
	}
	overlaySelect(t, m, "7")
	_, cmd := m.Update(enterMsg())
	if cmd == nil {
		t.Fatal("no score apply cmd")
	}
	m.Update(cmd())
	if gotMalID != 1 || gotScore != 7 {
		t.Errorf("applyScore got malID=%d score=%d, want 1/7", gotMalID, gotScore)
	}
	if m.items[0].Score != 7 {
		t.Errorf("item.Score = %v, want 7", m.items[0].Score)
	}
	if m.view[0].Score != 7 {
		t.Errorf("view row Score = %v, want 7 (view not rebuilt after apply)", m.view[0].Score)
	}

	// Remove Score → 0.
	m.Update(spaceMsg())
	overlaySelect(t, m, "Set Score")
	m.Update(enterMsg())
	overlaySelect(t, m, "Remove Score")
	_, cmd = m.Update(enterMsg())
	m.Update(cmd())
	if gotScore != 0 {
		t.Errorf("Remove Score: applyScore got %v, want 0", gotScore)
	}
	if m.items[0].Score != 0 {
		t.Errorf("item.Score = %v, want 0", m.items[0].Score)
	}
	if m.view[0].Score != 0 {
		t.Errorf("view row Score = %v, want 0 (view not rebuilt after apply)", m.view[0].Score)
	}

	// Off-list item: Set Score (and Remove) hidden.
	noList := []mal.Item{{MalID: 2, Title: "Beta", ListStatus: ""}}
	m2 := newAnimePicker(SourceSeason, "", animeLoadAll(noList), nil, applyScore, nil, nil, nil, false)
	loadAnime(m2, noList)
	if sliceContains(actionGroupLabels(""), "Set Score") {
		t.Errorf("off-list item should hide Set Score")
	}
}

// TestAnimePickerLatestEpisode verifies the focused airing anime's metadata shows
// watched/aired/total once the latest-aired fetch resolves.
func TestAnimePickerLatestEpisode(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "Airing A", TotalEps: 12, WatchedEps: 0, AirStatus: "currently_airing", ListStatus: "watching"}}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, func(*mal.Item) float64 { return 4 }, nil, false)
	loadAnime(m, items)
	// Size the picker directly — going through Update(tea.WindowSizeMsg) would run
	// focusCmd, which dispatches (and marks in-flight) the focus fetch, defeating
	// the explicit latestEpisodeCmd() call below.
	m.width, m.height = 80, 40
	m.recomputeLayout()
	m.fixScroll()

	// Before the fetch resolves: plain watched/total.
	if strings.Contains(m.View(), "ep 0/4/12") {
		t.Fatalf("before fetch, should not show aired")
	}
	cmd := m.latestEpisodeCmd()
	if cmd == nil {
		t.Fatal("latestEpisodeCmd returned nil for an airing anime")
	}
	m.Update(cmd()) // latestEpMsg → cache aired[1]=4
	if n, _ := m.aired.get(1); n != 4 {
		t.Errorf("aired cache for 1 = %v, want 4", n)
	}
	if !strings.Contains(m.View(), "ep 0/4/12") {
		t.Errorf("after fetch, metadata should show 'ep 0/4/12'")
	}
}

// TestAnimePickerLatestEpisodeOncePerSession verifies each anime's aired count
// is computed at most once per session: a 0/failed result is stored too, and
// latestEpisodeCmd then returns nil (no retry) for the rest of the session.
func TestAnimePickerLatestEpisodeOncePerSession(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "Airing A", TotalEps: 12, AirStatus: "currently_airing", ListStatus: "watching"}}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, func(*mal.Item) float64 { return 4 }, nil, false)
	loadAnime(m, items)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})

	// A computed 0 is stored too — once-per-session, no retry. (Recording now
	// happens at the fetch site, so simulate that instead of injecting a msg.)
	m.aired.Record(1, 0)
	if v, ok := m.aired.get(1); !ok || v != 0 {
		t.Errorf("after a 0 result, aired cache = (%v,%v); want (0,true) so it isn't refetched", v, ok)
	}
	// Already computed this session → no new fetch is dispatched.
	if cmd := m.latestEpisodeCmd(); cmd != nil {
		t.Errorf("latestEpisodeCmd = non-nil after a computed 0; want nil (once per session)")
	}
}

// TestAiredCacheSharedAcrossPickers verifies the session cache (owned by app.Run
// and overridden into each picker via RunAnimePicker) survives a picker remake
// (Esc-from-releases): a count computed in one picker is seen by the next and is
// not re-fetched on focus or prefetch.
func TestAiredCacheSharedAcrossPickers(t *testing.T) {
	cache := NewAiredCache()
	cache.put(1, 5) // pretend a previous picker computed it

	items := []mal.Item{{MalID: 1, Title: "A", AirStatus: "currently_airing", ListStatus: "watching"}}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil,
		func(*mal.Item) float64 { t.Errorf("focus fetch ran; item should be cached"); return 0 },
		func([]mal.Item) map[int]float64 { t.Errorf("prefetch ran; item should be cached"); return nil },
		false)
	m.aired = cache // mirror RunAnimePicker's override
	loadAnime(m, items)
	m.width, m.height = 80, 40
	m.recomputeLayout()
	m.fixScroll()

	if n, _ := m.aired.get(1); n != 5 {
		t.Errorf("shared cache lost entry: get(1)=%v, want 5", n)
	}
	if cmd := m.latestEpisodeCmd(); cmd != nil {
		t.Errorf("latestEpisodeCmd = non-nil; want nil (cached across pickers)")
	}
	if _, aired := m.selectPrefetchPage(true); len(aired) != 0 {
		t.Errorf("prefetch selected %v; want none (item cached)", malIDs(aired))
	}
}

// TestAnimePickerAiringProgress verifies the bottom-right aired-prefetch
// progress bar: its total counts only the anime the prefetch intends to fetch —
// airing (no-id and non-airing excluded), not completed, and kept by the current
// status filter — shows cached/total while incomplete, and hides when complete
// or when the prefetch is disabled.
func TestAnimePickerAiringProgress(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "A1", AirStatus: "currently_airing", ListStatus: "watching"},
		{MalID: 2, Title: "A2", AirStatus: "currently_airing"},
		{MalID: 3, Title: "A3", AirStatus: "currently_airing"},
		{MalID: 4, Title: "A4", AirStatus: "currently_airing"},
		{MalID: 5, Title: "F", AirStatus: "finished_airing"},                           // not airing: excluded
		{MalID: 0, Title: "X", AirStatus: "currently_airing"},                          // no id: excluded
		{MalID: 7, Title: "C", AirStatus: "currently_airing", ListStatus: "completed"}, // done: excluded
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil,
		bulkCount(0), false)
	loadAnime(m, items)
	m.filter.Status = "All" // every non-excluded airing anime counts (4)
	m.applyFilter()
	m.width, m.height = 100, 40
	m.recomputeLayout()

	m.aired.put(1, 8)
	m.aired.put(2, 0) // a failed 0 counts as done (once per session)
	out := m.View()
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[0], "aired eps") || !strings.Contains(lines[0], "░") || !strings.Contains(lines[0], "2/4") {
		t.Errorf("partial prefetch: header line should show 'aired eps [bar] 2/4', got:\n%q", lines[0])
	}
	if strings.Contains(lines[len(lines)-1], "aired eps") {
		t.Errorf("partial prefetch: help line should not carry the indicator")
	}

	// Complete → the bar hides.
	m.aired.put(3, 5)
	m.aired.put(4, 6)
	if out = m.View(); strings.Contains(out, "aired eps") || strings.Contains(out, "░") {
		t.Errorf("complete prefetch: bar should hide, got:\n%s", out)
	}

	// Scoped to the default "My List" filter: only item 1 counts — the bar
	// tracks 0/1 (the off-list bulk isn't in the total until a filter change
	// dispatches it) and hides with just that count cached.
	m.filter.Status = "My List"
	m.applyFilter()
	m.aired = NewAiredCache()
	m.aired.put(2, 5) // off-list: not in the My List total
	if p := m.airingProgress(80); !strings.Contains(p, "0/1") {
		t.Errorf("My List scope: airingProgress = %q, want it to contain 0/1 (total scoped to item 1)", p)
	}
	m.aired.put(1, 8)
	if p := m.airingProgress(80); p != "" {
		t.Errorf("My List scope: airingProgress = %q, want empty (1/1 done)", p)
	}
	m.filter.Status = "All"
	m.applyFilter()
	if p := m.airingProgress(80); !strings.Contains(p, "2/4") {
		t.Errorf("back on All: airingProgress = %q, want it to contain 2/4", p)
	}

	// Prefetch disabled → no bar even with counts missing.
	m2 := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	loadAnime(m2, items)
	m2.filter.Status = "All"
	m2.applyFilter()
	m2.width, m2.height = 100, 40
	m2.recomputeLayout()
	m2.aired.put(1, 8)
	if out = m2.View(); strings.Contains(out, "aired eps") || strings.Contains(out, "░") {
		t.Errorf("prefetch disabled: bar should hide, got:\n%s", out)
	}

	// A long header shrinks the budget; the form degrades instead of hiding:
	// bar shrinks, then drops, then the "aired eps" label drops.
	// (Back to the 2-of-4 state — the complete check above cached all four.)
	m.aired = NewAiredCache()
	m.aired.put(1, 8)
	m.aired.put(2, 0)
	for _, tc := range []struct {
		avail   int
		want    string // substring the form must contain ("" = hidden)
		notWant string // substring the form must NOT contain
	}{
		{avail: 40, want: "░"},                     // label + bar + count
		{avail: 14, want: "aired eps 2/4"},         // bar dropped, label kept
		{avail: 12, want: "2/4", notWant: "aired"}, // label dropped too
		{avail: 2, want: ""},                       // no room at all
	} {
		got := m.airingProgress(tc.avail)
		switch {
		case tc.want == "" && got != "":
			t.Errorf("airingProgress(%d) = %q; want hidden", tc.avail, got)
		case tc.want != "" && !strings.Contains(got, tc.want):
			t.Errorf("airingProgress(%d) = %q; want it to contain %q", tc.avail, got, tc.want)
		case tc.notWant != "" && strings.Contains(got, tc.notWant):
			t.Errorf("airingProgress(%d) = %q; want it without %q", tc.avail, got, tc.notWant)
		}
	}
}

// TestApplyLoadedClearsStaleInflight verifies a fresh load drops in-flight
// markers orphaned by a torn-down picker (Esc-back, provider switch), so this
// picker's prefetch isn't blocked for the inflightTTL — otherwise the progress
// bar would stall below its total until a much later reload re-fetches them.
func TestApplyLoadedClearsStaleInflight(t *testing.T) {
	items := []mal.Item{{MalID: 1, Title: "A", AirStatus: "currently_airing", ListStatus: "watching"}}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil,
		func(*mal.Item) float64 { return 3 },
		bulkCount(3),
		false)
	m.aired.markDispatched(77) // marker whose picker died mid-fetch
	m.applyLoaded(itemsLoadedMsg{items: items, source: m.source, season: m.season})
	if !m.aired.shouldFetch(77) {
		t.Errorf("stale in-flight marker survived applyLoaded; want retryable")
	}
}

// ---- release picker ----

// TestReleasePickerHeaderFitsWidth: the release picker's header line is joined
// outside any Width() box, so the TERMINAL wraps an over-wide one (long anime
// title + filter text) — pushing the fixed sections off-screen. The info part
// and the filter text are truncated to fit. Widest-line check allows the known
// +2 of the list box (its border renders outside Width()).
func TestReleasePickerHeaderFitsWidth(t *testing.T) {
	item := &mal.Item{Title: strings.Repeat("Very Long Anime Title ", 8), TotalEps: 12,
		WatchedEps: 3, ListStatus: "watching", AirStatus: "currently_airing"}
	all := []*playable.Release{mkRel("a", "1080p", 4, false)}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.filter.Filtering = true
	m.filter.FuzzyText = strings.Repeat("filter ", 8)
	m.applyFilter()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	maxw := 0
	for _, ln := range strings.Split(m.View(), "\n") {
		if w := lipgloss.Width(ln); w > maxw {
			maxw = w
		}
	}
	if maxw > 80+2 {
		t.Errorf("widest View line = %d cells, want <= %d (over-wide header wraps in the terminal)", maxw, 80+2)
	}
}

func TestReleasePickerRender(t *testing.T) {
	all := []*playable.Release{
		mkRel("Erai-raws", "1080p", 1, false),
		mkRel("SubsPlease", "1080p", 2, false),
		mkRel("EMBER", "720p", 1, false),
	}
	item := &mal.Item{Title: "Frieren", TotalEps: 28, WatchedEps: 11}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	out := m.View()
	if out == "" {
		t.Fatal("View returned empty string")
	}
	lines := strings.Split(out, "\n")
	if len(lines) > 24 {
		t.Errorf("View rendered %d lines, expected <= 24", len(lines))
	}
	if !strings.Contains(out, "rels") {
		t.Errorf("header missing rels count")
	}
}

// TestReleasePickerFilterEnterAccepts: Enter in filter mode keeps the filter
// applied and returns to normal mode (no select/quit). Guards the filter.go
// change that makes the fuzzy text persist beyond Filtering mode.
func TestReleasePickerFilterEnterAccepts(t *testing.T) {
	all := []*playable.Release{
		{Title: "Alpha 1080p", Group: "A", Resolution: "1080p"},
		{Title: "Beta 720p", Group: "B", Resolution: "720p"},
	}
	item := &mal.Item{Title: "Show"}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.filter.Episode = 0 // disable the default episode filter so only fuzzy applies
	m.applyFilter()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	m.Update(keyMsg('/'))
	m.Update(keyMsg('8')) // matches "1080p" (Alpha), not "720p" (Beta)
	if !m.filter.Filtering || len(m.view) != 1 {
		t.Fatalf("setup: want filter mode + 1 match, got Filtering=%v view=%d", m.filter.Filtering, len(m.view))
	}
	m.Update(enterMsg())
	if m.filter.Filtering {
		t.Errorf("after Enter: Filtering=true, want false (accept → normal mode)")
	}
	if m.filter.FuzzyText != "8" {
		t.Errorf("after Enter: FuzzyText=%q, want '8' (kept)", m.filter.FuzzyText)
	}
	if len(m.view) != 1 {
		t.Errorf("after Enter: view=%d, want 1 (filter still applied)", len(m.view))
	}
	if m.result.Release != nil {
		t.Errorf("after Enter: result.Release set; Enter must not select")
	}
	// Esc then discards it (re-enter filter mode and re-type first).
	m.Update(keyMsg('/'))
	m.Update(keyMsg('8'))
	m.Update(escMsg())
	if m.filter.FuzzyText != "" || len(m.view) != 2 {
		t.Errorf("after Esc: FuzzyText=%q view=%d, want '' and 2 (discarded)", m.filter.FuzzyText, len(m.view))
	}
}

func TestReleasePickerDefaultFilters(t *testing.T) {
	all := []*playable.Release{
		mkRel("a", "720p", 1, false),
		mkRel("b", "1080p", 2, false),
		mkRel("c", "2160p", 3, false),
		mkRel("d", "1080p", 4, false),
	}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 10}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	if m.filter.Quality != "" {
		t.Errorf("default quality = %q, want \"\" (all)", m.filter.Quality)
	}
	if m.filter.Episode != 11 {
		t.Errorf("default episode = %v, want 11", m.filter.Episode)
	}
}

func TestReleasePickerDefaultEpisodeFinished(t *testing.T) {
	all := []*playable.Release{
		mkRel("a", "1080p", 12, false),
	}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 12}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	if m.filter.Episode != 0 {
		t.Errorf("default episode (finished) = %v, want 0", m.filter.Episode)
	}
}

// TestReleasePickerEpisodeRestore seeds the provider-switch re-entry: a
// positive defaultEpisode re-opens on it, and DefaultEpisodeAll keeps "all"
// instead of recomputing the next-unwatched default.
func TestReleasePickerEpisodeRestore(t *testing.T) {
	all := []*playable.Release{mkRel("a", "1080p", 5, false)}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 3}

	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 7, false)
	if m.filter.Episode != 7 {
		t.Errorf("restored episode = %v, want 7", m.filter.Episode)
	}

	mAll := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, DefaultEpisodeAll, false)
	if mAll.filter.Episode != 0 {
		t.Errorf("restored episode (all) = %v, want 0", mAll.filter.Episode)
	}
}

// TestReleasePickerEpisodeDisabled verifies that with disableEpisode the default
// episode filter is 0 and 'e' is a no-op (latest-uploads mode).
func TestReleasePickerEpisodeDisabled(t *testing.T) {
	all := []*playable.Release{mkRel("a", "1080p", 5, false)}
	item := &mal.Item{Title: "Latest uploads"}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), true, nil, nil, nil, 0, false)
	if m.filter.Episode != 0 {
		t.Errorf("disabled default episode = %v, want 0", m.filter.Episode)
	}
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.Update(keyMsg('e'))
	if m.overlay.active() {
		t.Errorf("'e' opened an overlay in episodeDisabled mode")
	}
}

// TestReleasePickerProviderSwitch verifies the `:` palette's Provider commands:
// offered when a provider is wired and the view is per-anime (not the
// latest-uploads landing), the active one marked and a re-pick a no-op, the
// other one setting Result.SourceSwitch and quitting.
func TestReleasePickerProviderSwitch(t *testing.T) {
	all := []*playable.Release{mkRel("a", "1080p", 1, false)}
	m := newReleasePicker(&mal.Item{Title: "X", TotalEps: 12}, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	m.provider = "torrent"
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	cmds := m.releaseCommands()
	var torrentTitle, hianimeTitle string
	found := 0
	for _, c := range cmds {
		switch c.Intent {
		case "provider:torrent":
			torrentTitle, found = c.Title, found+1
		case "provider:hianime":
			hianimeTitle = c.Title
			found++
		}
	}
	if found != 2 {
		t.Fatalf("provider commands missing from palette (%d found)", found)
	}
	if !strings.HasPrefix(torrentTitle, "● ") || strings.HasPrefix(hianimeTitle, "● ") {
		t.Errorf("active marker wrong: torrent=%q hianime=%q", torrentTitle, hianimeTitle)
	}

	// Re-picking the active provider is a no-op.
	model, _ := m.applyCommand("provider:torrent")
	if rp := model.(*releasePicker); rp.result.SourceSwitch != "" {
		t.Errorf("active-provider pick set SourceSwitch=%q, want none", rp.result.SourceSwitch)
	}

	// Picking the other provider requests the switch and quits.
	model, cmd := m.applyCommand("provider:hianime")
	rp := model.(*releasePicker)
	if *rp.result != (Result{SourceSwitch: "hianime"}) {
		t.Errorf("expected only a provider switch to hianime, got %+v", rp.result)
	}
	if cmd == nil {
		t.Error("provider switch returned no quit cmd")
	}

	// The latest-uploads view (episodeDisabled) offers no switch: hianime
	// resolves per show, and that list spans many series.
	lat := newReleasePicker(&mal.Item{Title: "Latest uploads"}, "", "", "newest", fetchAll(all), true, nil, nil, nil, 0, false)
	lat.provider = "torrent"
	for _, c := range lat.releaseCommands() {
		if strings.HasPrefix(c.Intent, "provider:") {
			t.Errorf("latest-uploads view should hide provider commands, got %q", c.Intent)
		}
	}
}

func TestReleasePickerOverlayGroup(t *testing.T) {
	all := []*playable.Release{
		mkRel("Erai-raws", "1080p", 1, false),
		mkRel("SubsPlease", "1080p", 2, false),
	}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 0}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	m.Update(keyMsg('g'))
	if !m.overlay.active() || m.overlay.kind != overlayGroup {
		t.Fatalf("g did not open group overlay (active=%t kind=%v)", m.overlay.active(), m.overlay.kind)
	}
	if len(m.overlay.items) != 3 {
		t.Errorf("overlay items = %v, want 3", m.overlay.items)
	}
	m.Update(downMsg())
	m.Update(downMsg())
	m.Update(enterMsg())
	if m.filter.Group != "SubsPlease" {
		t.Errorf("Group = %q, want SubsPlease", m.filter.Group)
	}
	if m.overlay.active() {
		t.Errorf("overlay still active after Enter")
	}
}

func TestReleasePickerOverlayQuality(t *testing.T) {
	all := []*playable.Release{
		mkRel("a", "1080p", 1, false),
		mkRel("b", "720p", 2, false),
	}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 0}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	m.Update(keyMsg('r'))
	if !m.overlay.active() || m.overlay.kind != overlayQuality {
		t.Fatalf("r did not open quality overlay")
	}
	m.Update(enterMsg())
	if m.filter.Quality != "" {
		t.Errorf("Quality = %q, want \"\" (All)", m.filter.Quality)
	}
}

func TestReleasePickerOverlayEpisodeEnter(t *testing.T) {
	all := []*playable.Release{
		mkRel("a", "1080p", 1, false),
		mkRel("b", "1080p", 5, false),
		mkRel("c", "1080p", 5, false),
	}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 0}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.filter.Episode = 0
	m.applyFilter()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	m.Update(keyMsg('e'))
	m.Update(keyMsg('5'))
	m.Update(enterMsg())
	if m.filter.Episode != 5 {
		t.Errorf("Episode = %v, want 5", m.filter.Episode)
	}
	m.Update(releasesLoadedMsg{releases: all, ep: 5})
	if len(m.view) != 2 {
		t.Errorf("after ep=5 filter, view len = %v, want 2", len(m.view))
	}
}

func TestReleasePickerOverlayEpisodeEscCancels(t *testing.T) {
	all := []*playable.Release{
		mkRel("a", "1080p", 6, false),
	}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 5}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	if m.filter.Episode != 6 {
		t.Fatalf("setup: default episode = %v, want 6", m.filter.Episode)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.Update(keyMsg('e'))
	m.Update(keyMsg('1'))
	m.Update(keyMsg('0'))
	m.Update(escMsg())
	if m.filter.Episode != 6 {
		t.Errorf("Esc after typing: Episode = %v, want 6 (cancel restores)", m.filter.Episode)
	}
}

func TestReleasePickerSortOverlay(t *testing.T) {
	all := []*playable.Release{
		mkRel("a", "1080p", 1, false),
	}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 0}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	m.Update(keyMsg('s'))
	if !m.overlay.active() || m.overlay.kind != overlaySort {
		t.Fatalf("s did not open sort overlay")
	}
	// Cursor on Newest (0); move to Oldest (1), enter.
	m.Update(downMsg())
	m.Update(enterMsg())
	if m.filter.Sort != "oldest" {
		t.Errorf("Sort = %q, want oldest", m.filter.Sort)
	}
	if m.overlay.active() {
		t.Errorf("overlay still active after Enter")
	}
}

func TestReleasePickerSeederSort(t *testing.T) {
	all := []*playable.Release{
		{Episode: 1, Seeders: 0}, {Episode: 2, Seeders: 100}, {Episode: 1, Seeders: 17},
	}
	for _, provider := range []string{"torrent", "hianime"} {
		t.Run(provider, func(t *testing.T) {
			m := newReleasePicker(&mal.Item{TotalEps: 2}, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
			m.provider = provider
			loadReleases(m, all)
			m.Update(keyMsg('s'))
			inOverlay := false
			for i, label := range m.overlay.items {
				if label == "Most seeders" {
					inOverlay = true
					m.overlay.cursor = i
				}
			}
			inPalette := false
			for _, cmd := range m.releaseCommands() {
				if cmd.Intent == "sort:seeders" {
					inPalette = true
				}
			}
			want := provider == "torrent"
			if inOverlay != want || inPalette != want {
				t.Fatalf("Most seeders in overlay/palette = %v/%v, want %v in both", inOverlay, inPalette, want)
			}
			if !want {
				return
			}
			_, cmd := m.Update(enterMsg())
			if cmd != nil || m.filter.Sort != "seeders" || len(m.view) != 2 || m.view[0] != all[2] {
				t.Fatal("Most seeders should reorder only the loaded releases for episode 1")
			}
		})
	}
}

// TestReleasePickerEnterPlaysDDownloads verifies Enter selects play and 'd'
// selects download (the play/download prompt is gone).
func TestReleasePickerEnterPlaysDDownloads(t *testing.T) {
	all := []*playable.Release{
		mkRel("a", "1080p", 1, false),
	}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 0}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	m.Update(enterMsg())
	if m.result.Action != "play" || m.result.Release == nil {
		t.Errorf("Enter: Action=%q Release=%v, want play/<non-nil>", m.result.Action, m.result.Release)
	}

	// Fresh picker for the 'd' case.
	m = newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.Update(keyMsg('d'))
	if m.result.Action != "download" || m.result.Release == nil {
		t.Errorf("d: Action=%q Release=%v, want download/<non-nil>", m.result.Action, m.result.Release)
	}
}

// TestReleasePickerReusesCachedAired: when the anime picker cached the aired
// count on the item (AiredEps), the release picker seeds m.aired from it and
// skips the aired fetch — so entering the release screen doesn't re-fetch.
func TestReleasePickerReusesCachedAired(t *testing.T) {
	all := []*playable.Release{mkRel("a", "1080p", 1, false)}
	fn := func(*mal.Item) float64 { return 9 }

	cached := newReleasePicker(&mal.Item{MalID: 5, TotalEps: 12, AiredEps: 7}, "", "", "newest", fetchAll(all), false, nil, fn, nil, 0, false)
	if cached.aired != 7 {
		t.Errorf("cached: m.aired = %v, want 7 (reused from item.AiredEps)", cached.aired)
	}
	if cached.airedFetchCmd() != nil {
		t.Errorf("cached: airedFetchCmd = non-nil, want nil (no re-fetch)")
	}

	uncached := newReleasePicker(&mal.Item{MalID: 5, TotalEps: 12}, "", "", "newest", fetchAll(all), false, nil, fn, nil, 0, false)
	if uncached.aired != 0 {
		t.Errorf("uncached: m.aired = %v, want 0", uncached.aired)
	}
	if uncached.airedFetchCmd() == nil {
		t.Errorf("uncached: airedFetchCmd = nil, want a fetch cmd")
	}
}

// TestReleasePickerAiredFromSessionCache: when item.AiredEps is 0 (the anime was
// picked before its count was cached) but the session AiredCache holds the count
// (e.g. a prior release-picker entry fetched it), a re-entry must reuse the cached
// value — not leave the header at "?" nor re-fetch. Guards the play→re-enter bug.
func TestReleasePickerAiredFromSessionCache(t *testing.T) {
	all := []*playable.Release{mkRel("a", "1080p", 1, false)}
	calls := 0
	fn := func(*mal.Item) float64 { calls++; return 9 }

	cache := NewAiredCache()
	cache.put(5, 7) // the session already has 7 for malID 5

	m := newReleasePicker(&mal.Item{MalID: 5, TotalEps: 12}, "", "", "newest",
		fetchAll(all), false, nil, fn, cache, 0, false)
	if m.aired != 0 {
		t.Errorf("seed: m.aired = %v, want 0 (item.AiredEps is 0)", m.aired)
	}
	if cmd := m.airedFetchCmd(); cmd != nil {
		t.Errorf("airedFetchCmd = non-nil; want nil (cache has it, no fetch)")
	}
	if calls != 0 {
		t.Errorf("latestEpisode called %d times; want 0 (cached)", calls)
	}
	if m.aired != 7 {
		t.Errorf("after airedFetchCmd: m.aired = %v, want 7 (reused from cache)", m.aired)
	}
}

// TestReleasePickerActionsMenu verifies Space → Play/Download/Copy Magnet menu.
func TestReleasePickerActionsMenu(t *testing.T) {
	all := []*playable.Release{mkRel("a", "1080p", 1, false)}
	all[0].Magnet = "magnet:?xt=urn:btih:FAKE"
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 0}

	var copied string
	copyFn := func(s string) error { copied = s; return nil }

	// Play via the menu quits with action "play".
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, copyFn, nil, nil, 0, false)
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.Update(spaceMsg())
	if !m.overlay.active() || m.overlay.kind != overlayActions {
		t.Fatalf("Space did not open actions menu")
	}
	m.Update(enterMsg()) // cursor on Play (index 0)
	if m.result.Action != "play" || m.result.Release == nil {
		t.Errorf("Play: Action=%q Release=%v, want play/<non-nil>", m.result.Action, m.result.Release)
	}

	// Copy Magnet via the menu: copies the magnet, sets a toast, does NOT select.
	m2 := newReleasePicker(item, "", "", "newest", fetchAll(all), false, copyFn, nil, nil, 0, false)
	loadReleases(m2, all)
	m2.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m2.Update(spaceMsg())
	m2.overlay.cursor = 2 // Copy Magnet URL
	m2.Update(enterMsg())
	if copied != "magnet:?xt=urn:btih:FAKE" {
		t.Errorf("copyMagnet got %q, want the magnet", copied)
	}
	if m2.toast == "" {
		t.Errorf("toast not set after copy")
	}
	if m2.result.Release != nil {
		t.Errorf("Copy Magnet should not select a release")
	}
}

// TestReleasePickerEmptyEpisodeHint: when the provider had nothing for the
// filtered episode at all (vs. filters hiding fetched rows), the preview says
// so and points at the episode overlay — an unexplained empty screen reads as
// "broken" (the hianime player migration hid behind exactly this).
func TestReleasePickerEmptyEpisodeHint(t *testing.T) {
	item := &mal.Item{Title: "X", TotalEps: 13, WatchedEps: 12}

	// Fetch done, provider returned nothing for ep 13.
	m := newReleasePicker(item, "", "", "newest", fetchAll(nil), false, nil, nil, nil, 0, false)
	loadReleases(m, nil)
	m.filter.Episode = 13
	m.fetching = false
	m.applyFilter()
	if got := m.releaseDetail(layoutBrowser(100, 24)); !strings.Contains(got, "provider has no ep 13 yet") {
		t.Errorf("preview = %q, want the not-uploaded hint", got)
	}

	// Rows fetched but filters hide them: the generic message.
	all := []*playable.Release{mkRel("a", "1080p", 5, false)}
	m2 := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m2, all)
	m2.filter.Episode = 13
	m2.applyFilter()
	if got := m2.releaseDetail(layoutBrowser(100, 24)); !strings.Contains(got, "(no releases match)") {
		t.Errorf("preview = %q, want the generic no-match message", got)
	}
}

func TestReleasePickerEscBack(t *testing.T) {
	all := []*playable.Release{mkRel("a", "1080p", 1, false)}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 0}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.Update(escMsg())
	if !m.result.Back {
		t.Errorf("Esc did not set Back")
	}
}

// TestReleasePickerCyclicNav: 'k' at the first release wraps to the last; 'j' at
// the last wraps to the first.
func TestReleasePickerCyclicNav(t *testing.T) {
	all := []*playable.Release{
		mkRel("a", "1080p", 1, false),
		mkRel("b", "1080p", 2, false),
		mkRel("c", "1080p", 3, false),
	}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 0}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.filter.Episode = 0 // show all episodes so all 3 releases are in view
	m.applyFilter()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	m.cursor = 0
	m.Update(keyMsg('k'))
	if m.cursor != 2 {
		t.Errorf("k at first: cursor = %v, want 2 (wrap to last)", m.cursor)
	}
	m.Update(keyMsg('j'))
	if m.cursor != 0 {
		t.Errorf("j at last: cursor = %v, want 0 (wrap to first)", m.cursor)
	}
}

func TestReleasePickerEscInOverlayCancels(t *testing.T) {
	all := []*playable.Release{mkRel("a", "1080p", 1, false)}
	item := &mal.Item{Title: "X", TotalEps: 12, WatchedEps: 0}
	m := newReleasePicker(item, "", "", "newest", fetchAll(all), false, nil, nil, nil, 0, false)
	loadReleases(m, all)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.Update(keyMsg('g'))
	m.Update(escMsg())
	if m.overlay.active() {
		t.Errorf("overlay still active after Esc")
	}
	if m.result.Back {
		t.Errorf("Esc in overlay set Back (should only cancel overlay)")
	}
}

// ---- completed prompt (green-flash modal) ----

// TestCompletedPromptYesFlashes verifies 'y' marks result true and enters the
// green-flash phase (a tick later it quits).
func TestCompletedPromptYesFlashes(t *testing.T) {
	m := &completedPrompt{title: "Frieren", phase: phaseConfirm, result: false}
	model, _ := m.Update(enterMsg())
	cp := model.(*completedPrompt)
	if !cp.result {
		t.Errorf("Enter: result = false, want true")
	}
	if cp.phase != phaseDone {
		t.Errorf("Enter: phase = %v, want phaseDone", cp.phase)
	}
	// A success tick should now quit (tea.Quit is a non-nil cmd).
	model, cmd := cp.Update(successTickMsg{})
	if cmd == nil {
		t.Errorf("after tick, cmd = nil, want a tea.Quit cmd")
	}
	_ = model
}

// TestCompletedPromptEscIsNo verifies Esc/cancel means NO (not the old default-yes).
func TestCompletedPromptEscIsNo(t *testing.T) {
	m := &completedPrompt{title: "Frieren", phase: phaseConfirm, result: true}
	model, _ := m.Update(escMsg())
	cp := model.(*completedPrompt)
	if cp.result {
		t.Errorf("Esc: result = true, want false (cancel ≠ yes)")
	}
}

// TestRenderListOverlayScrolls verifies that a long overlay list is windowed
// around the cursor (with ↑/↓ hints) instead of rendering every item — the fix
// for the season filter overflowing its pane.
func TestRenderListOverlayScrolls(t *testing.T) {
	items := make([]string, 50)
	for i := range items {
		items[i] = fmt.Sprintf("Season %d", 2000+i)
	}
	out := renderListOverlayContent("Season", items, 40, 8)
	for _, must := range []string{"↑ more", "↓ more", "(50)"} {
		if !strings.Contains(out, must) {
			t.Errorf("windowed overlay missing %q\n%s", must, out)
		}
	}
	// The focused item must be present; far-off items must not be.
	if !strings.Contains(out, "Season 2040") {
		t.Errorf("cursor item missing from window")
	}
	if strings.Contains(out, "Season 2000") {
		t.Errorf("first item leaked into a scrolled-down window")
	}
	// And it must fit: never more than ~maxItems+title+hints lines.
	if got := len(strings.Split(out, "\n")); got > 12 {
		t.Errorf("rendered %d lines, expected a small windowed slice", got)
	}
}

// TestClampTopScrolloff verifies the vim-style scrolloff: the view keeps ~7
// lines of context above/below the cursor once scrolling engages, and never
// scrolls past the list ends.
func TestClampTopScrolloff(t *testing.T) {
	const ps, total = 20, 100
	wantBottom := func(c int) int { return c - (ps - 1) + scrollOff } // cursor sits 7 above the bottom edge

	if got := clampTop(5, 0, ps, total); got != 0 {
		t.Errorf("cursor=5 topItem=%d want 0 (within top scrolloff)", got)
	}
	if got := clampTop(50, 0, ps, total); got != wantBottom(50) {
		t.Errorf("cursor=50 topItem=%d want %d (cursor kept %d from bottom)", got, wantBottom(50), scrollOff)
	}
	// Cursor stays at a fixed view position while scrolling down (scrolloff margin).
	prev := clampTop(60, 0, ps, total)
	for c := 61; c < 80; c++ {
		cur := clampTop(c, prev, ps, total)
		if c-cur != c-1-prev { // view position unchanged
			t.Errorf("cursor=%d view-pos drifted: topItem %d→%d", c, prev, cur)
		}
		prev = cur
	}
	if got := clampTop(total-1, 0, ps, total); got != total-ps {
		t.Errorf("last cursor topItem=%d want %d (no scroll past end)", got, total-ps)
	}
	if got := clampTop(0, 50, ps, total); got != 0 {
		t.Errorf("cursor=0 topItem=%d want 0 (no scroll past start)", got)
	}
}

// firstLine returns the first newline-separated chunk of s.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// newAnimePickerForTest builds a Season picker with a no-op load and a sized window.
func newAnimePickerForTest() *animePicker {
	m := newAnimePicker(SourceSeason, "", animeLoadAll(nil), nil, nil, nil, nil, nil, false)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	return m
}

// TestAnimeLoadErrorRendered: a failed load sets loadErr and the empty list renders
// the error (without a login hint for non-auth errors).
func TestAnimeLoadErrorRendered(t *testing.T) {
	m := newAnimePickerForTest()
	model, _ := m.Update(itemsLoadedMsg{err: fmt.Errorf("boom: connection reset"), source: SourceSeason, season: m.season})
	m = model.(*animePicker)
	if m.loadErr == nil {
		t.Fatal("expected loadErr set on load failure")
	}
	out := m.View()
	if !strings.Contains(out, "MAL error: boom: connection reset") {
		t.Fatalf("expected error line in view, got:\n%s", out)
	}
	if strings.Contains(out, "press L to log in") {
		t.Fatal("non-auth error must not show the login hint")
	}
}

// TestAnimeLoadAuthErrorHint: an auth-flavored error adds "press L to log in".
func TestAnimeLoadAuthErrorHint(t *testing.T) {
	m := newAnimePickerForTest()
	model, _ := m.Update(itemsLoadedMsg{err: fmt.Errorf("GET /anime/season: 401 Unauthorized"), source: SourceSeason, season: m.season})
	m = model.(*animePicker)
	if !mal.IsAuthError(m.loadErr) {
		t.Fatalf("expected IsAuthError, got %v", m.loadErr)
	}
	out := m.View()
	if !strings.Contains(out, "press L to log in") {
		t.Fatalf("expected login hint in view, got:\n%s", out)
	}
}

// TestAuthOverlayKeys drives the account overlay's L/o/Esc actions and the global L.
func TestAuthOverlayKeys(t *testing.T) {
	// 'o' in the overlay → logout signal.
	m := newAnimePickerForTest()
	m.overlay.kind = animeOverlayAuth
	if model, _ := m.Update(keyMsg('o')); !model.(*animePicker).result.Logout {
		t.Fatal("expected result.Logout on 'o' in auth overlay")
	}

	// 'L' in the overlay → relogin signal.
	m = newAnimePickerForTest()
	m.overlay.kind = animeOverlayAuth
	if model, _ := m.Update(keyMsg('L')); !model.(*animePicker).result.Relogin {
		t.Fatal("expected result.Relogin on 'L' in auth overlay")
	}

	// Esc closes the overlay.
	m = newAnimePickerForTest()
	m.overlay.kind = animeOverlayAuth
	if model, _ := m.Update(escMsg()); model.(*animePicker).overlay.kind == animeOverlayAuth {
		t.Fatal("expected auth overlay closed on Esc")
	}

	// Global 'L' (no overlay) → relogin signal.
	m = newAnimePickerForTest()
	if model, _ := m.Update(keyMsg('L')); !model.(*animePicker).result.Relogin {
		t.Fatal("expected result.Relogin on global 'L'")
	}
}

// ---- anime session state (AnimeState) ----

// TestAnimeStateRestoreOptions: restoreState seeds source/season/status/sort,
// and unknown or inapplicable values keep their defaults (bogus sort; a status
// the restored source's overlay doesn't offer).
func TestAnimeStateRestoreOptions(t *testing.T) {
	m := newAnimePicker(SourceSeason, "", animeLoadAll(nil), nil, nil, nil, nil, nil, false)
	st := &AnimeState{
		restored: true,
		Source:   SourceList,
		Season:   "Winter 2020",
		Status:   "Watching",
		Sort:     "score",
	}
	m.restoreState(st)
	if m.source != SourceList {
		t.Errorf("source = %v, want SourceList", m.source)
	}
	if m.filter.Status != "Watching" {
		t.Errorf("status = %q, want Watching", m.filter.Status)
	}
	if m.filter.Sort != "score" {
		t.Errorf("sort = %q, want score", m.filter.Sort)
	}
	// Season applies to SourceSeason only — restoring SourceList forces "All".
	if m.season != mal.SeasonAll {
		t.Errorf("season = %q, want %q (season is SourceSeason-only)", m.season, mal.SeasonAll)
	}

	// Invalid values fall back to defaults.
	m2 := newAnimePicker(SourceSeason, "", animeLoadAll(nil), nil, nil, nil, nil, nil, false)
	m2.restoreState(&AnimeState{restored: true, Source: SourceList, Status: "Not in My List", Sort: "bogus"})
	if m2.filter.Status == "Not in My List" {
		t.Errorf("status %q must not restore under SourceList (not in statusOptionsMyList)", m2.filter.Status)
	}
	if m2.filter.Sort != m2.defaultSort() {
		t.Errorf("sort = %q, want default %q for unknown value", m2.filter.Sort, m2.defaultSort())
	}

	// nil state is a no-op.
	m3 := newAnimePicker(SourceSeason, "", animeLoadAll(nil), nil, nil, nil, nil, nil, false)
	m3.restoreState(nil)
	if m3.filter.Sort != m3.defaultSort() || m3.pendingCursor != -1 {
		t.Fatal("nil state must leave defaults untouched")
	}
}

// TestAnimeStateCursorRestoredAfterLoad: the session cursor applies to the
// first load only; a later load (view/season switch) resets it to 0.
func TestAnimeStateCursorRestoredAfterLoad(t *testing.T) {
	items := []mal.Item{
		{MalID: 1, Title: "A"}, {MalID: 2, Title: "B"}, {MalID: 3, Title: "C"},
	}
	m := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m.restoreState(&AnimeState{restored: true, Cursor: 2})

	model, _ := m.Update(itemsLoadedMsg{items: items, source: m.source, query: m.query, season: m.season})
	m = model.(*animePicker)
	if m.cursor != 2 {
		t.Fatalf("cursor after first load = %d, want 2 (restored)", m.cursor)
	}
	if m.pendingCursor != -1 {
		t.Fatalf("pendingCursor = %d after apply, want -1 (consumed)", m.pendingCursor)
	}

	// Second load (e.g. season change) resets to top.
	model, _ = m.Update(itemsLoadedMsg{items: items, source: m.source, query: m.query, season: m.season})
	m = model.(*animePicker)
	if m.cursor != 0 {
		t.Fatalf("cursor after second load = %d, want 0 (reset)", m.cursor)
	}

	// A cursor past the end clamps to the last row.
	m2 := newAnimePicker(SourceSeason, "", animeLoadAll(items), nil, nil, nil, nil, nil, false)
	m2.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m2.restoreState(&AnimeState{restored: true, Cursor: 99})
	model, _ = m2.Update(itemsLoadedMsg{items: items, source: m2.source, query: m2.query, season: m2.season})
	if got := model.(*animePicker).cursor; got != 2 {
		t.Fatalf("cursor past end = %d, want clamp to 2", got)
	}
}

// TestAnimeStateRoundTripServesCarriedList: saveState → restoreState carries
// the options AND the list — backward never re-fetches (the user-facing
// contract: leaving the release picker returns instantly). In-session row
// writes ride along (the carried slice is aliased), so a status set before
// exiting is still set after re-entry; only MAL-side changes made outside
// this session wait for the next process.
func TestAnimeStateRoundTripServesCarriedList(t *testing.T) {
	loads := 0
	load := AnimeLoad(func(AnimeSource, string, string) ([]mal.Item, error) {
		loads++
		return []mal.Item{{MalID: 1, Title: "A", WatchedEps: 3}}, nil
	})

	a := newAnimePicker(SourceSeason, "", load, nil, nil, nil, nil, nil, false)
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	if cmd := a.Init(); cmd != nil { // first picker: real load
		cmd()
	}
	if loads != 1 {
		t.Fatalf("setup: expected 1 load, got %d", loads)
	}

	st := NewAnimeState()
	a.saveState(st)

	// Re-entry: served from the carried list — no second load.
	b := newAnimePicker(SourceSeason, "", load, nil, nil, nil, nil, nil, false)
	b.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	b.restoreState(st)
	if cmd := b.Init(); cmd != nil {
		b.Update(cmd()) // run the load and deliver its (cached) msg
	}
	if loads != 1 {
		t.Fatalf("re-entry re-fetched (%d loads) — want the carried list, no network", loads)
	}
	if len(b.items) != 1 || b.items[0].Title != "A" {
		t.Fatalf("re-entry items = %v, want the carried list", b.items)
	}
	if b.filter.Sort != a.filter.Sort || b.filter.Status != a.filter.Status {
		t.Fatal("restore must carry the saved options")
	}

	// An in-session write persists into the carried rows for the NEXT entry.
	b.items[0].ListStatus = "on_hold"
	b.saveState(st)
	c := newAnimePicker(SourceSeason, "", load, nil, nil, nil, nil, nil, false)
	c.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	c.restoreState(st)
	if cmd := c.Init(); cmd != nil {
		c.Update(cmd())
	}
	if loads != 1 || len(c.items) != 1 || c.items[0].ListStatus != "on_hold" {
		t.Fatalf("third entry: loads=%d items=%+v — want carried rows with the session write", loads, c.items)
	}
}

// TestAnimeStateFreshIsNoOp: a never-saved AnimeState (fresh process, first
// open) must not restore anything — in particular the zero-value Source must
// not flip the picker off its default Season browse.
func TestAnimeStateFreshIsNoOp(t *testing.T) {
	m := newAnimePicker(SourceSeason, "", animeLoadAll(nil), nil, nil, nil, nil, nil, false)
	wantSource, wantSeason, wantStatus, wantSort := m.source, m.season, m.filter.Status, m.filter.Sort
	m.restoreState(NewAnimeState())
	if m.source != wantSource || m.season != wantSeason {
		t.Fatalf("fresh state changed source/season: %v/%q, want %v/%q", m.source, m.season, wantSource, wantSeason)
	}
	if m.filter.Status != wantStatus || m.filter.Sort != wantSort {
		t.Fatalf("fresh state changed status/sort: %q/%q, want %q/%q", m.filter.Status, m.filter.Sort, wantStatus, wantSort)
	}
	if m.pendingCursor != -1 {
		t.Fatalf("fresh state set pendingCursor=%d, want -1", m.pendingCursor)
	}
}

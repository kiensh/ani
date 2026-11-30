package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"ani/internal/mal"
	"ani/internal/playable"
	"ani/internal/ui"
)

// releasePicker is the release selection screen. Top: header (anime info +
// count) and filter badges. Middle: scrollable release list inside a bordered
// box. Bottom: preview of the focused release (title + magnet) and the help
// bar. All sections are FIXED height except the list, which scrolls internally
// — so the header, preview, and help never get pushed off-screen.
//
// Keys (when no overlay is active): j/k navigate, g group overlay, r quality
// overlay, e episode overlay, s sort overlay, / fuzzy filter, Enter select, Esc
// back to anime selection, Tab switch media source, q quit.
type releasePicker struct {
	all       []*playable.Release
	groups    []string // distinct groups, for the group overlay
	qualities []string // distinct qualities present, for the quality overlay
	item      *mal.Item
	debug     bool
	provider  string // active backend ("torrent"/"hianime") for the `:` palette switch

	// fetch returns the releases for a given episode (cached + scoped by the
	// caller). Invoked on demand: initially for the default episode, and again
	// whenever the user changes the episode filter.
	fetch    func(int) []*playable.Release
	fetching bool // a fetch is in flight; show "Loading…" in the list area

	// episodeDisabled suppresses the episode filter (the 'e' overlay and the
	// default-episode seed). Used for the latest-uploads landing screen, where
	// the list spans many series and per-episode filtering is meaningless.
	episodeDisabled bool

	filter  Filter
	overlay filterOverlay
	palette Palette // `:` command menu (every action, fuzzy-searchable)

	// copyMagnet copies a magnet URI to the clipboard (nil disables Copy Magnet).
	copyMagnet func(string) error
	toast      string // transient confirmation line (e.g. "✓ Magnet copied")

	// latestEpisode returns the latest aired episode for m.item (nil disables
	// the "watched/aired/total" header). aired is the display value for m.item;
	// airedCache is the shared session cache (once-per-session), shared with the
	// anime picker — airedFetchCmd consults it so a count already computed this
	// session (even 0) isn't re-fetched on entering releases.
	latestEpisode func(*mal.Item) float64
	aired         float64
	airedCache    *AiredCache

	// health tracks backend reachability for the session; the warning line shows
	// when the ACTIVE provider is down. nil disables.
	health *ProviderHealth

	view    []*playable.Release // filter.Apply(all)
	cursor  int
	topItem int

	width, height int

	result *Result
}

// DefaultEpisodeAll seeds the release picker's episode filter with "all"
// (episode 0). Only the provider-switch re-entry produces it: it must
// distinguish "the user had all selected" from "no override" (0), which would
// recompute the next-unwatched default.
const DefaultEpisodeAll = -1

func newReleasePicker(item *mal.Item, group, quality, sortName string, fetch func(int) []*playable.Release, disableEpisode bool, copyMagnet func(string) error, latestEpisode func(*mal.Item) float64, aired *AiredCache, defaultEpisode int, debug bool) *releasePicker {
	rp := &releasePicker{
		item:            item,
		debug:           debug,
		fetch:           fetch,
		fetching:        true, // the initial episode fetch is kicked off by Init
		episodeDisabled: disableEpisode,
		copyMagnet:      copyMagnet,
		latestEpisode:   latestEpisode,
		airedCache:      aired,
		result:          &Result{},
	}
	// Reuse the aired count cached by the anime picker (if any), so the header
	// shows immediately and Init doesn't re-fetch it.
	if item != nil {
		rp.aired = float64(item.AiredEps)
	}
	rp.filter.Group = group
	rp.filter.Quality = quality
	rp.filter.Sort = ui.NormalizeSort(sortName)
	// Default filter: caller may pass a specific episode (e.g. hianime's latest
	// available, or the episode restored across a provider switch);
	// DefaultEpisodeAll keeps "all"; otherwise compute next-unwatched from the
	// MAL item. Skipped when the episode filter is disabled (latest-uploads
	// view).
	if !disableEpisode && rp.filter.Episode == 0 && item != nil {
		if defaultEpisode > 0 {
			rp.filter.Episode = defaultEpisode
		} else if defaultEpisode != DefaultEpisodeAll {
			rp.filter.Episode = DefaultEpisode(item.WatchedEps, item.TotalEps)
		}
	}
	return rp
}

// releasesLoadedMsg carries the releases for one episode fetch. ep lets Update
// discard stale results when the user changed the episode again mid-fetch.
type releasesLoadedMsg struct {
	releases []*playable.Release
	ep       int
}

// fetchCmd returns a tea.Cmd that fetches the given episode's releases.
func (m *releasePicker) fetchCmd(ep int) tea.Cmd {
	fetch := m.fetch
	return func() tea.Msg {
		return releasesLoadedMsg{releases: fetch(ep), ep: ep}
	}
}

// AiredFailed is the aired-count sentinel for "the fetch itself failed" (provider
// down/blocked) — distinct from a real 0, which IS an answer. The pickers' hianime
// lookup returns it on error; the latestEpMsg handlers route it to
// AiredCache.fail so the id is retried later instead of being cached as a final 0
// (which pinned the display to "?" for the rest of the session during outages).
const AiredFailed = -1

// latestEpMsg carries the latest aired episode for the header anime. aired may be
// AiredFailed — see there.
type latestEpMsg struct {
	malID int
	aired float64
}

func (m *releasePicker) Init() tea.Cmd {
	return tea.Batch(m.fetchCmd(m.filter.Episode), m.airedFetchCmd())
}

// airedFetchCmd fetches the latest aired episode for the "watched/aired/total"
// header — unless the anime picker already cached it on the item (m.aired), in
// which case it returns nil so the picker reuses the cached value.
func (m *releasePicker) airedFetchCmd() tea.Cmd {
	if m.aired != 0 || m.item == nil || m.item.MalID == 0 || m.latestEpisode == nil {
		return nil
	}
	// Once-per-session: if the anime picker (or an earlier release-picker entry)
	// already computed this anime's count — even a 0 — don't re-fetch it. Reuse the
	// cached value into m.aired too: item.AiredEps can be stale/0 when the anime
	// was picked before its count was cached, and without this a re-entry after
	// play would leave the header at "?". A FAILED earlier fetch left no value, so
	// this path re-fetches it — each release-picker entry is one retry.
	if m.airedCache != nil && !m.airedCache.shouldFetch(m.item.MalID) {
		m.aired = m.airedCache.value(m.item.MalID)
		return nil
	}
	if m.airedCache != nil {
		m.airedCache.markDispatched(m.item.MalID)
	}
	item := m.item
	fn := m.latestEpisode
	cache := m.airedCache
	return func() tea.Msg {
		aired := fn(item)
		if cache != nil {
			// Record where the fetch runs: the count lands in the session
			// cache even if this picker is torn down before the msg arrives.
			cache.Record(item.MalID, aired)
		}
		return latestEpMsg{malID: item.MalID, aired: aired}
	}
}

func (m *releasePicker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.fixScroll()
		return m, nil

	case releasesLoadedMsg:
		return m.applyLoaded(msg)

	case clearToastMsg:
		m.toast = ""
		return m, nil

	case latestEpMsg:
		if m.item != nil && msg.malID == m.item.MalID {
			// The fetch goroutine already recorded the outcome (cache.Record);
			// a failure keeps "?" and stays retryable. Here we only display.
			m.aired = msg.aired
		}
		return m, nil

	case tea.KeyMsg:
		if m.palette.Active() {
			return m.handlePaletteKey(msg)
		}
		if m.overlay.active() {
			return m.handleOverlayKey(msg)
		}
		if opensCommands(msg, m.filter.Filtering) {
			m.palette.Open(m.releaseCommands())
			return m, nil
		}
		if m.filter.Filtering {
			return m.handleFilterKey(msg)
		}
		return m.handleKey(msg)
	}
	return m, nil
}

// applyLoaded ingests a fetched episode's releases: populate all/groups/
// qualities, clear the loading state, and kick off a background prefetch of the
// next episode (so the post-play loop is instant). Stale results (the user
// changed the episode again before this fetch returned) are discarded.
func (m *releasePicker) applyLoaded(msg releasesLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.ep != m.filter.Episode {
		return m, nil
	}
	m.all = msg.releases
	m.groups = DistinctGroups(m.all)
	m.qualities = DistinctQualities(m.all)
	m.fetching = false
	m.cursor = 0
	m.topItem = 0
	m.applyFilter()
	// Prefetch ep+1 into the session cache (no UI effect) so advancing is instant.
	if msg.ep > 0 {
		fetch := m.fetch
		next := msg.ep + 1
		return m, func() tea.Msg { fetch(next); return nil }
	}
	return m, nil
}

func (m *releasePicker) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "ctrl+c":
		m.result.Quit = true
		return m, tea.Quit
	case "esc":
		// Esc (outside filter/overlay mode) goes back to anime selection.
		// Quit is NOT set — Back distinguishes "back" from "quit".
		m.result.Back = true
		return m, tea.Quit
	case "tab":
		return m.applyCommand("source:movies")
	case "home":
		m.cursor = 0
		m.fixScroll()
	case "end":
		m.cursor = max(0, len(m.view)-1)
		m.fixScroll()
	case "ctrl+u":
		m.cursor -= m.pageSize()
		if m.cursor < 0 {
			m.cursor = 0
		}
		m.fixScroll()
	case "ctrl+d":
		m.cursor += m.pageSize()
		if m.cursor >= len(m.view) {
			m.cursor = max(0, len(m.view)-1)
		}
		m.fixScroll()
	case "up", "k":
		if len(m.view) > 0 {
			if m.cursor > 0 {
				m.cursor--
			} else {
				m.cursor = len(m.view) - 1 // wrap to bottom
			}
			m.fixScroll()
		}
	case "down", "j":
		if len(m.view) > 0 {
			if m.cursor < len(m.view)-1 {
				m.cursor++
			} else {
				m.cursor = 0 // wrap to top
			}
			m.fixScroll()
		}
	case "g":
		m.overlay.openGroup(m.groups, m.filter.Group)
		return m, nil
	case "r":
		m.overlay.openQuality(m.qualities, m.filter.Quality)
		return m, nil
	case "e":
		if m.episodeDisabled {
			return m, nil // episode filter N/A for the latest-uploads view
		}
		m.overlay.openEpisode(m.filter.Episode)
		return m, nil
	case "s":
		m.overlay.openSort(m.filter.Sort, m.provider)
		return m, nil
	case "/":
		m.filter.Filtering = true
		m.filter.FuzzyText = ""
		return m, nil
	case " ":
		// Open the per-release actions menu (Play / Download / Copy Magnet).
		if m.currentRelease() != nil {
			m.overlay.openActions()
			return m, nil
		}
	case "enter":
		// Enter plays immediately (no separate play/download prompt).
		if cur := m.currentRelease(); cur != nil {
			m.result.Release = cur
			m.result.Action = "play"
			return m, tea.Quit
		}
	case "d":
		// d downloads immediately.
		if cur := m.currentRelease(); cur != nil {
			m.result.Release = cur
			m.result.Action = "download"
			return m, tea.Quit
		}
	}
	return m, nil
}

// handleOverlayKey routes keys to the active overlay (group/quality list or
// episode input). Enter applies, Esc cancels.
func (m *releasePicker) handleOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.overlay.kind {
	case overlayEpisode:
		switch msg.String() {
		case "esc", "ctrl+c":
			// Esc cancels: restore the episode to its pre-overlay value. The
			// loaded set already matches it, so no re-fetch is needed.
			m.filter.Episode = m.overlay.prevEpisode
			m.overlay.close()
			m.applyFilter()
			return m, nil
		case "enter":
			m.overlay.applySelected(&m.filter)
			m.overlay.close()
			m.fetching = true
			return m, m.fetchCmd(m.filter.Episode)
		default:
			m.overlay.handleEpisodeKey(msg.String())
			return m, nil
		}
	}

	// List overlays (group / quality / sort / actions).
	switch msg.String() {
	case "esc", "ctrl+c":
		m.overlay.close()
		return m, nil
	case " ", "enter":
		// The actions menu doesn't go through applySelected — it picks an action.
		if m.overlay.kind == overlayActions {
			return m.applyAction()
		}
		m.overlay.applySelected(&m.filter)
		m.overlay.close()
		m.applyFilter()
		return m, nil
	case "up", "k":
		m.overlay.move(-1)
	case "down", "j":
		m.overlay.move(1)
	case "home":
		m.overlay.cursor = 0
	case "end":
		if n := len(m.overlay.items); n > 0 {
			m.overlay.cursor = n - 1
		}
	}
	return m, nil
}

// toastHold is how long the copy-magnet confirmation stays on screen.
const toastHold = 1200 * time.Millisecond

// clearToastMsg clears the transient toast line.
type clearToastMsg struct{}

// applyAction runs the chosen actions-menu item. Play/Download select the release
// and quit (same path as Enter/d); Copy Magnet copies to the clipboard and shows
// a brief toast, then returns to the list.
func (m *releasePicker) applyAction() (tea.Model, tea.Cmd) {
	sel := ""
	if m.overlay.cursor >= 0 && m.overlay.cursor < len(m.overlay.items) {
		sel = m.overlay.items[m.overlay.cursor]
	}
	cur := m.currentRelease()
	m.overlay.close()
	if cur == nil {
		return m, nil
	}
	switch sel {
	case "Play":
		m.result.Release = cur
		m.result.Action = "play"
		return m, tea.Quit
	case "Download":
		m.result.Release = cur
		m.result.Action = "download"
		return m, tea.Quit
	case "Copy Magnet URL":
		if m.copyMagnet != nil && cur.Magnet != "" {
			m.copyMagnet(cur.Magnet)
			m.toast = "✓ Magnet copied to clipboard"
			return m, tea.Tick(toastHold, func(time.Time) tea.Msg { return clearToastMsg{} })
		}
	}
	return m, nil
}

// handlePaletteKey drives the `:` command menu. On a selection it runs the
// chosen intent via applyCommand; Esc/Ctrl-C just close.
func (m *releasePicker) handlePaletteKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	done, sel := m.palette.HandleKey(msg)
	if done && sel {
		return m.applyCommand(m.palette.Selected().Intent)
	}
	return m, nil
}

// releaseCommands builds the palette's command list from live state: the groups
// and qualities present in the current episode's releases, the sort options, the
// per-release actions (when a release is focused), the view actions, and the
// provider switch (when scoped to one anime).
func (m *releasePicker) releaseCommands() []Command {
	cmds := mediaSourceCommands(MediaAnime)
	cmds = append(cmds,
		Command{Category: "Filter", Title: "Filter list…", Intent: "filter", Keywords: "search fuzzy"},
		Command{Category: "Filter", Title: "All groups", Intent: "group:", Keywords: "group audio"},
	)
	for _, g := range m.groups {
		cmds = append(cmds, Command{Category: "Filter", Title: "Group: " + g, Intent: "group:" + g, Keywords: "group audio"})
	}
	cmds = append(cmds, Command{Category: "Filter", Title: "All qualities", Intent: "quality:", Keywords: "quality resolution"})
	for _, q := range m.qualities {
		cmds = append(cmds, Command{Category: "Filter", Title: "Quality: " + q, Intent: "quality:" + q, Keywords: "quality resolution"})
	}
	if !m.episodeDisabled {
		cmds = append(cmds, Command{Category: "Filter", Title: "Set episode…", Intent: "episode", Keywords: "filter number"})
	}
	for _, o := range ui.ReleaseSortOptions(m.provider) {
		cmds = append(cmds, Command{Category: "Sort", Title: "Sort: " + o.Label, Intent: "sort:" + o.Value, Keywords: "order"})
	}
	if cur := m.currentRelease(); cur != nil {
		cmds = append(cmds,
			Command{Category: "Playback", Title: "Play focused", Intent: "play", Keywords: "stream watch"},
			Command{Category: "Playback", Title: "Download focused", Intent: "download", Keywords: "save"},
		)
		if m.copyMagnet != nil {
			cmds = append(cmds, Command{Category: "Playback", Title: "Copy magnet URL", Intent: "copy-magnet", Keywords: "clipboard link"})
		}
	}
	cmds = append(cmds,
		Command{Category: "Navigation", Title: "Back to anime", Intent: "back", Keywords: "esc return"},
		Command{Category: "Navigation", Title: "Quit", Intent: "quit", Keywords: "exit"},
	)
	// Provider switch: only when scoped to one anime (the latest-uploads view
	// has no show for hianime to resolve) and the provider was wired in.
	if m.provider != "" && !m.episodeDisabled {
		torrentActive := m.provider != "hianime"
		cmds = append(cmds,
			Command{Category: "Provider", Title: providerLabel("torrent", torrentActive), Intent: "provider:torrent", Keywords: "animetosho backend"},
			Command{Category: "Provider", Title: providerLabel("hianime", !torrentActive), Intent: "provider:hianime", Keywords: "stream backend"},
		)
	}
	return cmds
}

// applyCommand runs a palette intent, reusing the same mutators/flags as the
// direct keys and the Space actions menu. group:/quality:/sort: carry the value
// as a suffix ("All" → empty value).
func (m *releasePicker) applyCommand(intent string) (tea.Model, tea.Cmd) {
	switch {
	case intent == "play":
		if cur := m.currentRelease(); cur != nil {
			m.result.Release = cur
			m.result.Action = "play"
			return m, tea.Quit
		}
	case intent == "download":
		if cur := m.currentRelease(); cur != nil {
			m.result.Release = cur
			m.result.Action = "download"
			return m, tea.Quit
		}
	case intent == "copy-magnet":
		cur := m.currentRelease()
		if m.copyMagnet != nil && cur != nil && cur.Magnet != "" {
			m.copyMagnet(cur.Magnet)
			m.toast = "✓ Magnet copied to clipboard"
			return m, tea.Tick(toastHold, func(time.Time) tea.Msg { return clearToastMsg{} })
		}
	case intent == "episode":
		if !m.episodeDisabled {
			m.overlay.openEpisode(m.filter.Episode)
		}
	case intent == "filter":
		m.filter.Filtering = true
		m.filter.FuzzyText = ""
	case intent == "back":
		m.result.Back = true
		return m, tea.Quit
	case intent == "quit":
		m.result.Quit = true
		return m, tea.Quit
	case intent == "source:anime":
		return m, nil
	case intent == "source:movies":
		m.result.MediaSwitch = MediaMovies
		return m, tea.Quit
	case strings.HasPrefix(intent, "provider:"):
		// Switch backend for THIS anime (app.Run applies it and re-opens the
		// release picker under the new provider).
		src := strings.TrimPrefix(intent, "provider:")
		if (src != "torrent" && src != "hianime") || src == m.provider {
			return m, nil // unknown or already active: no-op
		}
		m.result.SourceSwitch = src
		return m, tea.Quit
	case strings.HasPrefix(intent, "group:"):
		m.filter.Group = strings.TrimPrefix(intent, "group:")
		m.applyFilter()
	case strings.HasPrefix(intent, "quality:"):
		m.filter.Quality = strings.TrimPrefix(intent, "quality:")
		m.applyFilter()
	case strings.HasPrefix(intent, "sort:"):
		value := strings.TrimPrefix(intent, "sort:")
		if ui.SortForProvider(value, m.provider) == value {
			m.filter.Sort = value
			m.applyFilter()
		}
	}
	return m, nil
}

func (m *releasePicker) handleFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "ctrl+c":
		// Esc discards the filter (vim: abort search) and returns to normal mode.
		m.filter.Filtering = false
		m.filter.FuzzyText = ""
		m.applyFilter()
		m.fixScroll()
		return m, nil
	case "enter":
		// Enter accepts the filter (vim: keep the pattern) and returns to normal
		// mode with the filter still applied — it does not select the release.
		m.filter.Filtering = false
		m.fixScroll()
		return m, nil
	case "up":
		if m.cursor > 0 {
			m.cursor--
			m.fixScroll()
		}
		return m, nil
	case "down":
		if m.cursor < len(m.view)-1 {
			m.cursor++
			m.fixScroll()
		}
		return m, nil
	case "backspace":
		if len(m.filter.FuzzyText) > 0 {
			r := []rune(m.filter.FuzzyText)
			m.filter.FuzzyText = string(r[:len(r)-1])
			m.applyFilter()
		} else {
			m.filter.Filtering = false
			m.applyFilter()
		}
		return m, nil
	case "ctrl+w":
		m.filter.FuzzyText = dropLastWord(m.filter.FuzzyText)
		m.applyFilter()
		return m, nil
	default:
		if isPrintable(msg) {
			m.filter.FuzzyText += msg.String()
			m.applyFilter()
			return m, nil
		}
	}
	return m, nil
}

// applyFilter recomputes the visible slice from the current filter state and
// clamps the cursor.
func (m *releasePicker) applyFilter() {
	m.view = m.filter.Apply(m.all)
	if m.cursor >= len(m.view) {
		m.cursor = max(0, len(m.view)-1)
	}
	m.fixScroll()
}

func (m *releasePicker) currentRelease() *playable.Release {
	if m.cursor < 0 || m.cursor >= len(m.view) {
		return nil
	}
	return m.view[m.cursor]
}

// Fixed section heights. The list fills everything these leave behind.
const (
	rpHeaderLines  = 2 // anime info + count, then filter badges
	rpPreviewLines = 3 // title + detail + magnet
	rpHelpLines    = 1
	rpListBorders  = 2 // bordered box top + bottom
)

// listHeight is the FIXED number of rows the scrolling list area may occupy.
// Header, badges, preview, and help are always visible (Bug 6).
func (m *releasePicker) listHeight() int {
	if m.height == 0 {
		return 20
	}
	h := m.height - rpHeaderLines - rpPreviewLines - rpListBorders - rpHelpLines
	if h < 1 {
		h = 1
	}
	return h
}

// pageSize returns the number of list items visible inside the bordered box.
// listHeight includes borders; content area is listHeight - 2.
func (m *releasePicker) pageSize() int {
	ps := m.listHeight() - 2 // subtract top+bottom border
	if ps < 1 {
		ps = 1
	}
	return ps
}

func (m *releasePicker) fixScroll() {
	m.topItem = clampTop(m.cursor, m.topItem, m.pageSize(), len(m.view))
}

func (m *releasePicker) View() string {
	if m.width == 0 {
		return "Loading releases…"
	}
	if m.palette.Active() {
		var selected string
		var preview func(int, int) string
		if r := m.currentRelease(); r != nil {
			selected = r.Title
			preview = func(w, _ int) string {
				body := m.renderPreviewAt(w)
				if m.item == nil || m.item.MalID <= 0 {
					return body
				} // latest uploads and AniDB-only rows have no MAL identity
				status := ui.ColoredStatus(m.item.ListStatus)
				if status == "" {
					status = "unknown"
				}
				return "MAL: " + status + "  " + ui.FormatProgress(m.item.WatchedEps, m.item.TotalEps, m.aired, m.item.AirStatus) + "\n" + body
			}
		}
		return m.palette.Screen(m.width, m.height, "Anime · Releases", selected, preview)
	}

	// Header line 1: anime info + count. (FIXED) The line is joined outside any
	// Width() box, so the TERMINAL wraps an over-wide one — which pushes the
	// fixed sections (and the list) off-screen. Truncate the info part, then the
	// filter text, to always fit m.width.
	h1 := animeSourceHeader(m.provider) + "  "
	rels := fmt.Sprintf("%d rels", len(m.view))
	filtering := m.filter.Filtering || m.filter.FuzzyText != ""
	cursor := ""
	if m.filter.Filtering {
		cursor = "▏"
	}
	if info := ui.MALItemHeader(m.item, m.aired); info != "" {
		budget := m.width - lipgloss.Width(h1) - lipgloss.Width("  ·  ") - len(rels)
		if filtering {
			budget -= len("  filter: ") + len([]rune(cursor)) // room for the filter suffix
		}
		if budget > 0 {
			h1 += HeaderStyle.MaxWidth(budget).Render(info) + "  ·  "
		}
	}
	h1 += FaintStyle.Render(rels)
	if filtering {
		budget := 0
		if m.width > 0 {
			budget = m.width - lipgloss.Width(h1) - len("  filter: ") - len([]rune(cursor))
		}
		h1 += "  " + FaintStyle.Render("filter: ") + clip(m.filter.FuzzyText, budget) + cursor
	}

	line := lipgloss.NewStyle().MaxWidth(m.width)
	h1 = line.Render(h1)
	// Header line 2: view and filter badges. (FIXED)
	h2 := line.Render(m.renderBadges())

	// List area: scrolls WITHIN a fixed height, bordered. While a fetch is in
	// flight show a "Loading…" state; an overlay replaces the whole list region
	// (border included) so the fixed header/preview/help stay put.
	var listArea string
	switch {
	case m.overlay.active():
		listArea = OverlayBorderStyle.
			Width(m.width).
			Height(m.listHeight()).
			Render(m.renderOverlayContent())
	case m.fetching:
		listArea = ListBorderStyle.
			Width(m.width).
			Height(m.listHeight()).
			Render(m.loadingText())
	default:
		listArea = ListBorderStyle.
			Width(m.width).
			Height(m.listHeight()).
			Render(m.renderList())
	}

	// Preview of the focused release. (FIXED)
	preview := m.renderPreview()

	helpText := rpHelpText
	switch {
	case m.overlay.active():
		helpText = "Enter apply  Esc cancel"
	case m.filter.Filtering:
		helpText = "Type to filter  Ctrl+P commands  Enter keep  Esc clear"
	}
	help := HelpStyle.MaxWidth(m.width).Render(helpText)
	if m.toast != "" {
		// Transient confirmation (e.g. "✓ Magnet copied") in place of the help line.
		help = lipgloss.NewStyle().Foreground(colorSuccess).Bold(true).Render(m.toast)
	} else if w := m.healthWarning(); w != "" {
		// A down active provider replaces the help line — always visible, no
		// layout shift. (The toast wins for its 1.2s life; the warning returns.)
		help = ErrorStyle.Render(w)
	}

	return lipgloss.JoinVertical(lipgloss.Left, h1, h2, listArea, preview, help)
}

// healthWarning is the backend-down warning for the help line: the ACTIVE
// provider only — a down backend the user isn't using never shows here. Empty
// when it's reachable (or tracking is off).
func (m *releasePicker) healthWarning() string {
	if m.health == nil {
		return ""
	}
	return m.health.Warning(m.provider)
}

// loadingText is the message shown in the list area while an episode fetch is
// in flight.
func (m *releasePicker) loadingText() string {
	if m.filter.Episode > 0 {
		return FaintStyle.Render(fmt.Sprintf("Loading episode %d…", m.filter.Episode))
	}
	return FaintStyle.Render("Loading releases…")
}

// renderBadges renders the active-filter badges line: group / quality / episode
// / sort, each label underlining its shortcut key. Active filters are yellow;
// the rest are dim.
func (m *releasePicker) renderBadges() string {
	group := ui.GroupLabel(m.filter.Group)
	view := "Releases"
	if m.episodeDisabled {
		view = "Latest uploads"
	}
	parts := []string{
		conditionalBadge("view:"+view, true),
		filterBadge("group", "g", group, m.filter.Group != ""),
	}
	qLabel := qualityLabel(m.filter.Quality)
	parts = append(parts, filterBadge("resolution", "r", qLabel, m.filter.Quality != ""))
	if !m.episodeDisabled {
		ep := "all"
		if m.filter.Episode > 0 {
			ep = fmt.Sprintf("%d", m.filter.Episode)
		}
		parts = append(parts, filterBadge("ep", "e", ep, m.filter.Episode > 0))
	}
	parts = append(parts, filterBadge("sort", "s", ui.NormalizeSort(m.filter.Sort), false))
	return strings.Join(parts, " ")
}

const rpHelpText = "Tab source: Movies & TV  : command  Enter play  / filter  d download  Esc back  q quit  j/k move"

// renderList draws the visible slice of the filtered list with a cursor glyph.
// Each line is rendered independently with a full style reset so the selected
// highlight never leaks into adjacent rows. The selected row gets the full
// glyph + SelectedStyle; other rows are plain strings.
func (m *releasePicker) renderList() string {
	ps := m.pageSize()
	end := m.topItem + ps
	if end > len(m.view) {
		end = len(m.view)
	}
	// Content width inside the list border: -2 (left+right border) -2 (glyph).
	avail := m.width - 2 - len(CursorGlyph)
	if avail < 4 {
		avail = 4
	}
	var b strings.Builder
	for i := m.topItem; i < end; i++ {
		text := clip(ui.RenderReleaseLine(m.view[i]), avail)
		var line string
		if i == m.cursor {
			line = SelectedStyle.Render(CursorGlyph + text)
		} else {
			line = "  " + text
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	// Pad with blank lines so the list ALWAYS fills the content area exactly.
	// This prevents lipgloss.JoinVertical from collapsing the fixed layout.
	for i := end - m.topItem; i < ps; i++ {
		b.WriteByte('\n')
	}
	return b.String()
}

func (m *releasePicker) renderPreview() string { return m.renderPreviewAt(m.width) }

func (m *releasePicker) renderPreviewAt(width int) string {
	cur := m.currentRelease()
	if width < 20 {
		width = 20
	}
	// Always exactly rpPreviewLines (3) lines — truncate, never wrap.
	lines := make([]string, 0, rpPreviewLines)
	if cur == nil {
		if len(m.all) == 0 && !m.fetching && m.filter.Episode > 0 {
			// The provider had nothing for this episode at all (vs. filters
			// hiding fetched rows) — usually "not uploaded yet", which an
			// unexplained empty screen never says.
			lines = append(lines, FaintStyle.Render(fmt.Sprintf("(provider has no ep %d yet — press e to pick another)", m.filter.Episode)))
		} else {
			lines = append(lines, FaintStyle.Render("(no releases match)"))
		}
	} else {
		lines = append(lines, TitleStyle.Render(ui.Truncate(cur.Title, width)))
		detail := ui.RenderReleaseLine(cur)
		lines = append(lines, ProgressStyle.Render(ui.Truncate(detail, width)))
		if magnet := cur.Magnet; magnet != "" {
			short := magnet
			if len([]rune(short)) > width-9 {
				short = string([]rune(short)[:width-10]) + "…"
			}
			lines = append(lines, FaintStyle.Render(ui.Truncate("magnet: "+short, width)))
		} else {
			lines = append(lines, "")
		}
	}
	// Pad to exactly rpPreviewLines.
	for len(lines) < rpPreviewLines {
		lines = append(lines, "")
	}
	return strings.Join(lines[:rpPreviewLines], "\n")
}

// renderOverlayContent renders the active overlay's inner content (no border —
// the caller wraps it in the overlay box). Group/quality show a selectable,
// scrolling list; episode shows a text-input prompt.
func (m *releasePicker) renderOverlayContent() string {
	switch m.overlay.kind {
	case overlayGroup:
		return renderListOverlayContent("Group", m.overlay.items, m.overlay.cursor, max(1, m.pageSize()-1))
	case overlayQuality:
		return renderListOverlayContent("Quality", m.overlay.items, m.overlay.cursor, max(1, m.pageSize()-1))
	case overlaySort:
		return renderListOverlayContent("Sort", m.overlay.items, m.overlay.cursor, max(1, m.pageSize()-1))
	case overlayActions:
		return renderListOverlayContent("Actions", m.overlay.items, m.overlay.cursor, max(1, m.pageSize()-1))
	case overlayEpisode:
		title := TitleStyle.Render("Episode (blank = all, Esc cancel)")
		input := SelectedStyle.Render("▶ " + m.overlay.text + "▏")
		return title + "\n" + input
	}
	return ""
}

// renderListOverlayContent renders the inner content of a list overlay: a title
// line, then a windowed slice of items centered on the cursor so a long list
// scrolls inside the pane instead of overflowing. maxItems is the available item
// rows; ↑/↓ hints mark when more items exist off-screen.
func renderListOverlayContent(title string, items []string, cursor, maxItems int) string {
	n := len(items)
	if n > 0 {
		title = fmt.Sprintf("%s (%d)", title, n)
	}
	lines := []string{TitleStyle.Render(title)}

	top, end := 0, n
	if maxItems > 0 && n > maxItems {
		avail := maxItems - 2 // reserve room for the ↑/↓ hint lines
		if avail < 1 {
			avail = 1
		}
		top = cursor - avail/2
		if top < 0 {
			top = 0
		}
		if top > n-avail {
			top = n - avail
		}
		end = top + avail
		if top > 0 {
			lines = append(lines, FaintStyle.Render("  ↑ more"))
		}
	}
	for i := top; i < end; i++ {
		if i == cursor {
			lines = append(lines, SelectedStyle.Render(CursorGlyph+items[i]))
		} else {
			lines = append(lines, "  "+items[i])
		}
	}
	if end < n {
		lines = append(lines, FaintStyle.Render("  ↓ more"))
	}
	return strings.Join(lines, "\n")
}

// conditionalBadge renders active when on, otherwise dim.
func conditionalBadge(text string, on bool) string {
	if on {
		return BadgeStyle.Render(" " + text + " ")
	}
	return InactiveBadgeStyle.Render(" " + text + " ")
}

// filterBadge renders a filter badge whose label underlines its shortcut key
// ([g]roup, [r]esolution, s[t]atus — the letter that opens the filter's
// overlay). key is underlined at its first occurrence in label; the rest
// matches conditionalBadge (active yellow, inactive dim).
func filterBadge(label, key, value string, on bool) string {
	style := InactiveBadgeStyle
	if on {
		style = BadgeStyle
	}
	i := strings.Index(label, key)
	if i < 0 {
		return style.Render(" " + label + ":" + value + " ")
	}
	return style.Render(" "+label[:i]) +
		style.Underline(true).Render(label[i:i+len(key)]) +
		style.Render(label[i+len(key):]+":"+value+" ")
}

func qualityLabel(q string) string {
	if q == "" {
		return "all"
	}
	return q
}

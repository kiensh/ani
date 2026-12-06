package tui

import (
	"context"
	"fmt"
	"strings"

	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
)

// MovieTracker handles the picker's explicit, confirmed actions. Navigation and
// launching playback never call these methods; post-playback policy lives in app.
type MovieTracker interface {
	AddWatchlist(context.Context, trakt.Title) error
	CompletePlayback(context.Context, trakt.Title, *trakt.Episode) (trakt.Completion, error)
}

// Capture the exact row when the action is chosen. The confirmation is not a
// second picker: neither title names nor season/episode numbers resolve an ID.
type movieTrackForm struct {
	title     trakt.Title
	episode   *trakt.Episode // only set when marking an individual episode watched
	watchlist bool
	saving    bool
}

func movieTitleLabel(t trakt.Title) string {
	if t.Year > 0 {
		return fmt.Sprintf("%s (%d)", t.Name, t.Year)
	}
	return t.Name
}

func movieTargetLabel(t trakt.Title, e *trakt.Episode) string {
	label := movieTitleLabel(t)
	if e != nil {
		label += fmt.Sprintf(" S%02dE%02d", e.Season, e.Number)
	}
	return label
}

func (f *movieTrackForm) label() string { return movieTargetLabel(f.title, f.episode) }

// movieSelectionLabel identifies the same target in the Space menu, command
// palette and (via movieTargetLabel) the subsequent write confirmation.
func (m *moviePicker) movieSelectionLabel() string {
	t, ok := m.focusedMovie()
	if !ok || m.dialog.mode != movieAccountClosed {
		return ""
	}
	var ep *trakt.Episode
	if m.stage == movieEpisodes {
		eps := m.episodes()
		if i := m.cursor[movieEpisodes]; i >= 0 && i < len(eps) {
			ep = &eps[i]
		}
	}
	return movieTargetLabel(t, ep)
}

type traktWriteMsg struct {
	id     int
	result MoviePlaybackResult
	err    error
}

func (m *moviePicker) actionTitle() (trakt.Title, bool) {
	if m.cancel != nil || m.subPrompt != nil || m.dialog.mode != movieAccountClosed || m.track != nil || m.play {
		return trakt.Title{}, false
	}
	t, ok := m.focusedMovie()
	return t, ok && m.rowCount() > 0 && t.ID > 0
}

func (m *moviePicker) titleActions() []Command {
	t, ok := m.actionTitle()
	if !ok {
		return nil
	}
	var cmds []Command
	if listed, _ := m.status.listed(t); m.view != movieWatchlist || !listed {
		label := "Add to My Watchlist"
		if t.Kind == "series" {
			label = "Add series to My Watchlist"
		}
		cmds = append(cmds, Command{Category: "Actions", Title: label, Intent: "trakt:add-watchlist", Keywords: "save plan to watch trakt status w"})
	}
	if t.Kind == "movie" || m.stage == movieEpisodes {
		label := "Mark movie as watched"
		if m.stage == movieEpisodes {
			label = "Mark episode as watched"
		}
		cmds = append(cmds, Command{Category: "Actions", Title: label, Intent: "trakt:mark-watched", Keywords: "complete seen history trakt status m"})
	}
	return cmds
}

func (m *moviePicker) openTitleActionMenu() {
	actions := m.titleActions()
	if len(actions) == 0 {
		return
	}
	labels := make([]string, len(actions))
	for i, a := range actions {
		labels[i] = a.Title
	}
	menu := newListMenu(labels, "", true)
	m.actionMenu = &menu
}

func (m *moviePicker) titleActionKey(msg tea.KeyMsg) tea.Cmd {
	switch m.actionMenu.handleKey(msg) {
	case menuCancel:
		m.actionMenu = nil
	case menuChoose:
		selected := m.actionMenu.selected()
		m.actionMenu = nil
		// Use the label, not a row number: filtering or a status reply may
		// have changed which actions are currently available.
		for _, a := range m.titleActions() {
			if a.Title == selected {
				return m.applyMovieCommand(a.Intent)
			}
		}
	}
	return nil
}

func (m *moviePicker) openTrackForm(watchlist bool) tea.Cmd {
	t, ok := m.actionTitle()
	if !ok {
		return nil
	}
	if listed, _ := m.status.listed(t); watchlist && m.view == movieWatchlist && listed {
		m.notice = t.Name + " is already on your Trakt watchlist."
		return nil
	}
	f := &movieTrackForm{title: t, watchlist: watchlist}
	if !watchlist && t.Kind != "movie" {
		if t.Kind != "series" || m.stage != movieEpisodes {
			m.problem = "Select an episode to mark watched (not the whole series)."
			return nil
		}
		e := m.episodes()[m.cursor[movieEpisodes]]
		if e.ID <= 0 || e.Season < 0 || e.Number <= 0 {
			m.problem = "Cannot mark an episode without a Trakt episode ID, season and number."
			return nil
		}
		f.episode = &e
	}
	if !m.connected {
		m.offerLogin()
		return nil
	}
	m.problem, m.notice = "", ""
	m.track = f
	return nil
}

func (m *moviePicker) trackKey(key string) tea.Cmd {
	f := m.track
	if f.saving {
		return nil // Enter must not submit a write twice
	}
	switch key {
	case "esc", "q":
		m.track = nil
	case "enter":
		f.saving = true
		ctx, id := m.beginRequest()
		a := m.account
		return func() tea.Msg {
			msg := traktWriteMsg{id: id}
			if f.watchlist {
				msg.err = a.AddWatchlist(ctx, f.title)
				if msg.err == nil {
					msg.result.Notice = f.title.Name + " is on your Trakt watchlist."
				}
			} else {
				completion, err := a.CompletePlayback(ctx, f.title, f.episode)
				msg.result = TraktPlaybackResult(f.title, f.episode, completion)
				msg.err = err
			}
			return msg
		}
	}
	return nil
}

func (m *moviePicker) savedTrack(msg traktWriteMsg) tea.Cmd {
	f := m.track
	if f == nil || !f.saving || m.cancel == nil || msg.id != m.request {
		return nil
	}
	m.stopLoad()
	m.track = nil
	m.resetStatus()
	if f.watchlist {
		// A timeout adding to the list may have reached Trakt, too.
		m.invalidateAccountShelves()
	}
	m.applyPlaybackResult(msg.result, msg.err)
	if (f.watchlist && msg.err == nil) || msg.result.HistoryConfirmed {
		m.status.confirmed = f // only the exact movie, series-list entry or episode
	}
	if m.stage == movieTitles && m.shelfStale {
		return m.loadBrowse()
	}
	return nil
}

func (m *moviePicker) trackView() string {
	f := m.track
	action := "Mark watched on Trakt?"
	if f.watchlist {
		action = "Add to My Watchlist?"
	}
	id := f.title.ID
	if f.episode != nil {
		id = f.episode.ID
	}
	help := "Enter confirm · Esc cancel"
	if f.saving {
		help = "Saving to Trakt…"
	}
	lines := []string{HeaderStyle.Render(action), TitleStyle.Render(clipANSI(f.label(), max(10, m.width-2))), FaintStyle.Render(fmt.Sprintf("Trakt #%d", id))}
	if !f.watchlist {
		lines = append(lines, "Completed titles may leave your watchlist.")
	}
	return strings.Join(append(lines, HelpStyle.Render(help)), "\n")
}

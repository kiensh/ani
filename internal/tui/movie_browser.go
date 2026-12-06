package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Movies, series, seasons and episodes populate Anime's browser slots. Trakt
// supplies entries/status; none of the list, modal or preview chrome lives here.
func (m *moviePicker) browserPage(l browserLayout) browserPage {
	account := "signed out"
	if m.connected {
		account = "connected"
	}
	p := browserPage{source: MediaMovies, catalog: "Trakt", account: account, palette: &m.palette}
	if m.dialog.mode == movieAccountClosed && m.track == nil && m.subPrompt == nil {
		p.preview = m.previewText(l)
	}
	heading := m.heading()
	view := m.view.label()
	if m.stage == movieSeasons {
		view = "Seasons"
	}
	if m.stage == movieEpisodes {
		view = "Episodes"
	}
	p.summary = HeaderStyle.Render(heading)
	p.badges = conditionalBadge("view:"+view, true)
	p.list = browserList{title: browserListTitle(view, m.rowCount()), count: m.rowCount(), cursor: m.cursor[m.stage], top: m.top[m.stage], row: func(i int) string {
		switch m.stage {
		case movieTitles:
			t := m.titles[i]
			return "[" + t.Kind + "] " + movieTitleLabel(t)
		case movieSeasons:
			s := m.seasons[i]
			return fmt.Sprintf("Season %d  ·  %d episodes", s, len(m.bySeason[s]))
		case movieEpisodes:
			e := m.episodes()[i]
			return fmt.Sprintf("S%02dE%02d  %s", e.Season, e.Number, e.Name)
		}
		return ""
	}}
	p.list.empty = wrap(m.emptyBrowseHint(), l.listW)
	// A successful history update and a failed cleanup/readback can coexist.
	// Keep both facts visible, even if their combined text exceeds the footer.
	feedback, style := m.notice, ProgressStyle
	if m.problem != "" {
		if feedback != "" {
			feedback += " · "
		}
		feedback += m.problem
		style = ErrorStyle
	}
	if feedback != "" {
		p.notice = style.Render(feedback)
		if p.preview != "" && l.detailH > 0 && lipgloss.Width(feedback) > l.width {
			p.preview = style.Render(wrap(feedback, l.detailW)) + "\n" + p.preview
		}
	}
	p.help = "Tab source: Anime  v view  : command  / search  Enter select  q quit  j/k move"
	if m.stage == movieTitles && m.view == movieWatchlist {
		p.help = "Tab Anime  v view  : Watched Movies / In Progress  / search  q quit"
	}
	if len(m.titleActions()) > 0 {
		p.help = "Space actions  " + p.help
	}
	if m.canAttachSubtitle() {
		p.help += "  s subtitle"
	}
	if m.stage == movieSearch {
		field := "Search: " + string(m.query)
		if m.editing {
			field += "▏"
		} else if len(m.query) == 0 {
			field += "/ to enter a title"
		}
		p.leftOverride = TitleStyle.Render("Search Trakt") + "\n" + field
		p.help = "Type a title  Enter search  Ctrl+P commands  Esc back"
	}
	if m.cancel != nil && m.track == nil && m.dialog.mode == movieAccountClosed {
		p.leftOverride = FaintStyle.Render("Loading…  Esc cancels")
	}
	switch {
	case m.subPrompt != nil:
		p.modal = m.subtitleView()
	case m.dialog.mode != movieAccountClosed:
		p.modal = m.accountView()
	case m.track != nil:
		p.modal = m.trackView()
	case m.actionMenu != nil:
		p.leftOverride = m.actionMenu.content("Actions", l.listH)
		p.selected = m.movieSelectionLabel()
		p.help = listMenuHelp
	}
	if m.palette.Active() && m.dialog.mode == movieAccountClosed {
		p.selected = m.movieSelectionLabel()
	}
	if m.problem != "" && p.list.count == 0 && p.modal == "" && p.leftOverride == "" {
		p.list.empty = strings.TrimSpace(ErrorStyle.Render(wrap(m.problem, l.listW)) + "\n" + p.list.empty)
		p.notice = ProgressStyle.Render(m.notice) // the read/write error is already in the list
	}
	return p
}

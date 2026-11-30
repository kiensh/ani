package tui

import (
	"fmt"

	"ani/internal/mal"
	"ani/internal/ui"
)

// The MAL adapter supplies Anime's fields and actions, not a second renderer.
func (m *animePicker) browserPage(l browserLayout) browserPage {
	p := browserPage{source: MediaAnime, provider: providerShortName(m.provider), summary: m.headerText(), badges: m.renderBadges(), palette: &m.palette}
	if m.provider == "" {
		p.provider = ""
	}
	p.headerRight = m.airingProgress
	p.help = "Tab source: Movies & TV"
	if m.query == "" {
		p.help += "  v view"
	}
	p.help += "  : command  / filter  Enter select  q quit  j/k move"
	if w := m.healthWarning(); w != "" {
		p.notice = ErrorStyle.Render(w)
	}
	label := "Anime"
	if m.seriesView {
		label = "Series"
	}
	p.list = browserList{title: browserListTitle(label, len(m.view)), count: len(m.view), cursor: m.cursor, top: m.topItem, row: func(i int) string {
		it := m.view[i]
		s := ui.RenderMALLine(it)
		if m.seriesView {
			if rel := m.seriesLabels[it.MalID]; rel != "" {
				s = rel + " · " + s
			}
		}
		return s
	}}
	if m.filter.Filtering || m.filter.FuzzyText != "" {
		p.list.title += FaintStyle.Render("  filter: ") + m.filter.FuzzyText
		if m.filter.Filtering {
			p.list.title += "▏"
			p.help = "Type to filter  Ctrl+P commands  Enter keep  Esc clear"
		}
	}
	if m.loadErr != nil && len(m.view) == 0 {
		msg := fmt.Sprintf("MAL error: %v", m.loadErr)
		if mal.IsAuthError(m.loadErr) {
			msg += " — press L to log in"
		}
		p.list.empty = ErrorStyle.Render(wrap(msg, l.listW))
	}
	if m.seriesBuilding {
		p.leftOverride = FaintStyle.Render("Loading series: " + m.seriesBuildingTitle + "…")
	} else if m.loading {
		p.leftOverride = FaintStyle.Render("Loading anime…")
	}
	if !m.loading {
		p.preview = m.renderMetadataAt(l.detailW, l.detailH)
	}
	if it := m.renderItem(); it != nil && !m.loading && (m.overlay.kind == animeOverlayActions || m.palette.Active()) {
		p.selected = it.Title
	}
	if m.overlay.active() {
		p.help = "Enter apply  Esc back"
		switch m.overlay.kind {
		case animeOverlayConfirm:
			p.modal = m.renderConfirmModal()
		case animeOverlayAuth:
			p.modal = m.renderAuthStatusModal()
		case animeOverlayEpisode:
			p.leftOverride = TitleStyle.Render("Episodes watched (Enter = set, Esc = back)") + "\n" + SelectedStyle.Render("▶ "+m.overlay.text+"▏")
		default:
			p.leftOverride = m.overlay.content(m.overlay.kind.String(), l.listH)
			if m.overlay.kind == animeOverlayActions {
				p.help = listMenuHelp
			}
		}
	}
	return p
}

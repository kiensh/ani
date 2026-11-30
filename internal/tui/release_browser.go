package tui

import (
	"fmt"
	"strings"

	"ani/internal/ui"
)

// Release providers supply rows and actions to the same browser as titles.
func (m *releasePicker) browserPage(l browserLayout) browserPage {
	view := "Releases"
	if m.episodeDisabled {
		view = "Latest uploads"
	}
	p := browserPage{source: MediaAnime, provider: providerShortName(m.provider), summary: FaintStyle.Render(fmt.Sprintf("%d rels", len(m.view))), badges: m.renderBadges(), palette: &m.palette, help: rpHelpText}
	if m.provider == "" {
		p.provider = ""
	}
	p.list = browserList{title: browserListTitle(view, len(m.view)), count: len(m.view), cursor: m.cursor, top: m.topItem, row: func(i int) string { return ui.RenderReleaseLine(m.view[i]) }}
	if r := m.currentRelease(); r != nil && m.palette.Active() {
		p.selected = r.Title
	}
	if m.filter.Filtering || m.filter.FuzzyText != "" {
		p.list.title += FaintStyle.Render("  filter: ") + m.filter.FuzzyText
		if m.filter.Filtering {
			p.list.title += "▏"
			p.help = "Type to filter  Ctrl+P commands  Enter keep  Esc clear"
		}
	}
	if m.fetching {
		p.leftOverride = FaintStyle.Render(m.loadingText())
	}
	if m.overlay.active() {
		p.leftOverride = m.renderOverlayContent()
		p.help = "Enter apply  Esc cancel"
	}
	p.preview = m.releaseDetail(l)
	if m.toast != "" {
		p.notice = ProgressStyle.Render(m.toast)
	} else if w := m.healthWarning(); w != "" {
		p.notice = ErrorStyle.Render(w)
	}
	return p
}

func (m *releasePicker) releaseDetail(l browserLayout) string {
	var card detailCard
	if r := m.currentRelease(); r != nil {
		card.title = r.Title
		parts := []string{r.Group, r.Resolution}
		if r.IsBatch {
			parts = append(parts, "Batch")
		} else if r.Episode > 0 {
			parts = append(parts, fmt.Sprintf("Episode %d", r.Episode))
		}
		if !r.IsStream() {
			parts = append(parts, ui.HumanSize(r.SizeBytes), fmt.Sprintf("%d seeders · %d leechers", r.Seeders, r.Leechers))
		}
		card.overview = strings.Join(parts, "  ")
		if r.Magnet != "" {
			card.note = "magnet: " + r.Magnet
		}
	} else if len(m.all) == 0 && !m.fetching && m.filter.Episode > 0 {
		card.overview = fmt.Sprintf("(provider has no ep %d yet — press e to pick another)", m.filter.Episode)
	} else {
		card.note = "(no releases match)"
	}
	if m.item != nil && m.item.MalID > 0 {
		s := ui.ColoredStatus(m.item.ListStatus)
		if s == "" {
			s = "unknown"
		}
		card.status = []string{"MAL: " + s}
		card.progress = ui.FormatProgress(m.item.WatchedEps, m.item.TotalEps, m.aired, m.item.AirStatus)
	}
	return card.render(l.detailW, l.detailH)
}

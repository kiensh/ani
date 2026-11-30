package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// A source supplies data, formatted rows, and its own actions. The original
// Anime browser owns all screen composition: switching catalogs never swaps in
// another list widget, detail pane, or command-mode frame.
type browserSource interface {
	browserPage(browserLayout) browserPage
}

type browserPage struct {
	source                     MediaSource
	catalog, provider, account string
	summary                    string
	headerRight                func(int) string // optional load progress fitted to remaining cells
	badges, selected           string
	list                       browserList
	leftOverride, modal        string
	preview                    string
	palette                    *Palette
	help, notice               string
}

type browserList struct {
	title              string
	count, cursor, top int
	row                func(int) string
	empty              string
}

type browserLayout struct {
	width, height                  int
	side                           bool
	listW, listH, detailW, detailH int // content dimensions; exclude borders
	coverCols, coverRows           int
}

func layoutBrowser(w, h int) browserLayout {
	l := browserLayout{width: w, height: h}
	paneH := h - 3 // source header, badges and a pinned footer
	if w >= 66 {
		l.side = true
		left := clamp(w*60/100, 35, 60) // Anime's original split, capped for readable previews
		l.listW, l.detailW = left-2, w-left-2
		l.listH, l.detailH = max(1, paneH-2), max(1, paneH-2)
	} else {
		l.listW, l.detailW = max(1, w-2), max(1, w-2)
		l.listH = max(1, paneH-2)
		if h >= 12 {
			l.listH = clamp((paneH-4)/2, 2, 8)
			l.detailH = max(1, paneH-4-l.listH)
		}
	}
	l.coverCols = min(40, l.detailW)
	l.coverRows = min(14, max(0, l.detailH-detailCardTextRows))
	return l
}

func (l browserLayout) pageSize() int {
	if l.listH == 0 {
		return 20
	}
	return max(1, l.listH-1)
}

func (list browserList) content(l browserLayout) string {
	lines := []string{paletteTruncate(list.title, l.listW)}
	if list.count == 0 {
		return strings.Join(append(lines, list.empty), "\n")
	}
	top, end := l.visibleRows(list.cursor, list.top, list.count)
	for i := top; i < end; i++ {
		label := paletteTruncate(list.row(i), max(1, l.listW-lipgloss.Width(CursorGlyph)))
		if i == list.cursor {
			lines = append(lines, SelectedStyle.Render(CursorGlyph+label))
		} else {
			lines = append(lines, "  "+label)
		}
	}
	return strings.Join(lines, "\n")
}

// visibleRows is the exact half-open window drawn by the shared list and used
// by poster preloading; keep both in sync when the browser is resized.
func (l browserLayout) visibleRows(cursor, top, count int) (int, int) {
	top = clampTop(cursor, top, l.pageSize(), count)
	return top, min(count, top+l.pageSize())
}

func browserListTitle(title string, n int) string {
	return TitleStyle.Render(title) + FaintStyle.Render(fmt.Sprintf("  (%d)", n))
}

// scrollOff is the minimum number of context lines kept visible above and below
// the cursor while scrolling a list pane (vim-style scrolloff).
const scrollOff = 7

// clampTop returns the topItem that keeps cursor visible in a page of pageSize
// items (out of total), with at least scrollOff lines of context above and
// below. scrollOff is capped to (pageSize-1)/2 for tiny windows, and topItem is
// clamped to [0, total-pageSize] so the list never scrolls past its ends.
func clampTop(cursor, topItem, pageSize, total int) int {
	ps := pageSize
	so := scrollOff
	if 2*so+1 > ps {
		so = (ps - 1) / 2
	}
	if so < 0 {
		so = 0
	}
	if cursor < topItem+so {
		topItem = cursor - so
	}
	if cursor > topItem+ps-1-so {
		topItem = cursor - (ps - 1) + so
	}
	if topItem < 0 {
		topItem = 0
	}
	if maxTop := max(0, total-ps); topItem > maxTop {
		topItem = maxTop
	}
	return topItem
}

// All pickers use the same cursor rules: arrows/j/k wrap, paging clamps.
func moveList(key string, pos, n, page int) (int, bool) {
	if n <= 0 {
		return pos, false
	}
	switch key {
	case "up", "k":
		return (pos + n - 1) % n, true
	case "down", "j":
		return (pos + 1) % n, true
	case "home":
		return 0, true
	case "end":
		return n - 1, true
	case "ctrl+u", "pgup":
		return max(0, pos-max(1, page)), true
	case "ctrl+d", "pgdown":
		return min(n-1, pos+max(1, page)), true
	}
	return pos, false
}

func renderBrowser(width, height int, src browserSource) string {
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}
	l := layoutBrowser(width, height)
	return l.render(src.browserPage(l))
}

func (l browserLayout) render(p browserPage) string {
	name := "Anime"
	if p.source == MediaMovies {
		name = "Movies & TV"
	}
	header := HeaderStyle.Render("Source: " + name)
	if p.provider != "" {
		header += ProviderStyle.Render("  ·  Provider: " + p.provider)
	}
	if p.catalog != "" {
		header += ProviderStyle.Render("  ·  Catalog: " + p.catalog)
	}
	if p.account != "" {
		header += FaintStyle.Render("  ·  Account: " + p.account)
	}
	if p.summary != "" {
		header += "  " + p.summary
	}
	if p.headerRight != nil {
		if right := p.headerRight(l.width - lipgloss.Width(header) - 1); right != "" {
			if gap := l.width - lipgloss.Width(header) - lipgloss.Width(right); gap > 0 {
				header += strings.Repeat(" ", gap) + right
			}
		}
	}
	badges, help := p.badges, HelpStyle.Render(p.help)
	left := p.leftOverride
	commands := p.palette != nil && p.palette.Active()
	if commands {
		p.modal = "" // the palette may be opened from the optional account welcome
		if l.width > 0 && (l.height < 7 || l.width < 8) {
			return lipgloss.NewStyle().MaxWidth(l.width).MaxHeight(max(1, l.height)).Render(p.palette.View(l.width, max(1, l.height)))
		}
		left = TitleStyle.Render("Commands") + "\n" + p.palette.View(l.listW, l.pageSize())
		help = HelpStyle.Render(commandHelp(l.width))
	} else if p.notice != "" {
		help = p.notice
	}
	if p.selected != "" {
		badges = TitleStyle.Render("Selected: ") + strings.Join(strings.Fields(p.selected), " ") + "  " + badges
	}
	if p.modal != "" {
		// Use Anime's centered account/confirmation dialog for either backend.
		w := max(1, min(70, l.width-6, lipgloss.Width(p.modal)))
		body := ModalBorderStyle.Render(lipgloss.NewStyle().Width(w).MaxHeight(max(1, l.height-6)).Render(p.modal))
		body = lipgloss.Place(l.width, max(1, l.height-2), lipgloss.Center, lipgloss.Center, body)
		return strings.Join([]string{paletteTruncate(header, l.width), paletteTruncate(badges, l.width), body}, "\n")
	}
	if left == "" {
		left = p.list.content(l)
	}
	box := func(style lipgloss.Style, text string, w, h int) string {
		return style.Width(w).Render(fitPaneHeight(paletteTruncate(text, w), h))
	}
	panes := box(ListBorderStyle, left, l.listW, l.listH)
	if l.detailH > 0 {
		right := box(PreviewBorderStyle, p.preview, l.detailW, l.detailH)
		if l.side {
			panes = lipgloss.JoinHorizontal(lipgloss.Top, panes, right)
		} else {
			panes += "\n" + right
		}
	}
	return lipgloss.NewStyle().MaxWidth(l.width).MaxHeight(l.height).Render(strings.Join([]string{paletteTruncate(header, l.width), paletteTruncate(badges, l.width), panes, paletteTruncate(help, l.width)}, "\n"))
}

func commandHelp(width int) string {
	for _, s := range []string{"Type to filter · ↑/↓ select · Enter run · Esc close", "↑/↓ · Enter run · Esc close"} {
		if lipgloss.Width(s)+1 <= width {
			return s
		}
	}
	return "Enter run · Esc close"
}

package tui

import (
	"slices"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Command is one searchable action in the `:` command palette. Intent is an
// opaque key the owning picker interprets in its applyCommand switch (e.g.
// "sort:score", "play", "provider:hianime"); Title + Keywords drive the fuzzy
// filter; Category groups rows when the filter is empty.
type Command struct {
	Category string
	Title    string
	Keywords string
	Intent   string
}

// Palette is the screen-agnostic `:` fuzzy command menu. A picker rebuilds its
// Command list from live state on each Open (so it reflects the current filters,
// the focused item, login state, provider, etc.) and hands it over; the Palette
// owns the input text, the filtered view, and the cursor. It never knows what an
// action does — HandleKey returns the chosen Intent for the picker to run.
//
// Reuses the package's existing primitives: fuzzyMatch for filtering,
// dropLastWord for ctrl-w, isPrintable for text input, and the OverlayBorderStyle
// / SelectedStyle / CursorGlyph / FaintStyle look for rendering (via the owning
// picker's border, the same way the filter overlays are drawn).
type Palette struct {
	all      []Command
	filtered []Command
	input    []rune
	cursor   int
	open     bool
	rows     int // last known available command-rows (set by View; used for pgup/dn)

	selected Command
}

// Groups occupy the same slots in every picker; omit groups with no available
// commands. Within a group preserve the picker's order (especially title actions).
var commandGroups = []string{"Source", "View", "Actions", "Playback", "Filter", "Sort", "Series", "Provider", "Account", "Navigation"}

func groupRank(category string) int {
	if i := slices.Index(commandGroups, category); i >= 0 {
		return i
	}
	return len(commandGroups)
}

// Open takes a snapshot of the commands without rearranging the caller's slice.
func (p *Palette) Open(all []Command) {
	p.all = slices.Clone(all)
	slices.SortStableFunc(p.all, func(a, b Command) int {
		if order := groupRank(a.Category) - groupRank(b.Category); order != 0 {
			return order
		}
		return strings.Compare(a.Category, b.Category)
	})
	p.filtered = p.all
	p.input = nil
	p.cursor = 0
	p.open = true
	p.selected = Command{}
}

// Active reports whether the palette is capturing input.
func (p *Palette) Active() bool { return p.open }

// Close deactivates the palette without a selection.
func (p *Palette) Close() { p.open = false }

// Selected returns the chosen command after HandleKey signals a selection.
func (p *Palette) Selected() Command { return p.selected }

// HandleKey processes one key. done=true means the palette should close: if
// selected is also true, the caller runs Selected().Intent (then closes). Esc /
// Ctrl-C close without a selection.
func (p *Palette) HandleKey(msg tea.KeyMsg) (done, selected bool) {
	switch msg.String() {
	case "esc", "ctrl+c", "ctrl+p":
		p.Close()
		return true, false
	case "enter":
		if len(p.filtered) > 0 {
			p.selected = p.filtered[p.cursor]
			p.Close()
			return true, true
		}
	case "up":
		p.move(-1, true) // arrows cycle (wrap)
	case "down":
		p.move(1, true)
	case "home":
		p.cursor = 0
	case "end":
		if n := len(p.filtered); n > 0 {
			p.cursor = n - 1
		}
	case "ctrl+u", "pgup":
		for i := 0; i < p.pageStep(); i++ {
			p.move(-1, false) // paging clamps at the ends (no wrap)
		}
	case "ctrl+d", "pgdown":
		for i := 0; i < p.pageStep(); i++ {
			p.move(1, false)
		}
	case "backspace":
		if len(p.input) > 0 {
			p.input = p.input[:len(p.input)-1]
			p.refilter()
		}
	case "ctrl+w":
		p.input = []rune(dropLastWord(string(p.input)))
		p.refilter()
	default:
		if !msg.Alt && (msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace) {
			if msg.Type == tea.KeySpace {
				p.input = append(p.input, ' ')
			} else {
				// Fast typing and bracketed paste can deliver a whole command in one message.
				for _, r := range msg.Runes {
					if unicode.IsPrint(r) {
						p.input = append(p.input, r)
					}
				}
			}
			p.refilter()
		}
	}
	return false, false
}

// pageStep is how many rows ctrl-u/d jumps — one screenful minus the overlap.
func (p *Palette) pageStep() int {
	if p.rows > 1 {
		return p.rows - 1
	}
	return 1
}

// move advances the cursor by delta. wrap=true cycles past the ends (used by
// ↑/↓); wrap=false clamps at the first/last item (used by Ctrl-U/D paging).
func (p *Palette) move(delta int, wrap bool) {
	n := len(p.filtered)
	if n == 0 {
		p.cursor = 0
		return
	}
	p.cursor += delta
	if wrap {
		for p.cursor < 0 {
			p.cursor += n
		}
		p.cursor %= n
		return
	}
	if p.cursor < 0 {
		p.cursor = 0
	} else if p.cursor >= n {
		p.cursor = n - 1
	}
}

// Prefer the visible command name over incidental hits in categories and keywords.
// The active-choice bullet is decoration, not part of the name being searched.
type commandMatch int

const (
	exactTitle commandMatch = iota
	titlePrefix
	titleSubstring
	literalContext
	fuzzyTitle
	fuzzyContext
	noCommandMatch
)

func rankCommand(c Command, needle string) commandMatch {
	title := strings.ToLower(strings.TrimPrefix(c.Title, "● "))
	switch {
	case title == needle:
		return exactTitle
	case strings.HasPrefix(title, needle):
		return titlePrefix
	case strings.Contains(title, needle):
		return titleSubstring
	}
	context := strings.ToLower(c.Category) + " " + title + " " + strings.ToLower(c.Keywords)
	switch {
	case strings.Contains(context, needle):
		return literalContext
	case fuzzyMatch(title, needle):
		return fuzzyTitle
	case fuzzyMatch(context, needle):
		return fuzzyContext
	default:
		return noCommandMatch
	}
}

func (p *Palette) refilter() {
	needle := strings.ToLower(strings.TrimSpace(string(p.input)))
	p.cursor = 0 // after each edit, Enter should run the best match for the new query
	if needle == "" {
		p.filtered = p.all
		return
	}
	// Iterate in normal palette order so ties are stable without re-sorting p.all.
	var byRank [noCommandMatch][]Command
	for _, c := range p.all {
		if rank := rankCommand(c, needle); rank != noCommandMatch {
			byRank[rank] = append(byRank[rank], c)
		}
	}
	p.filtered = slices.Concat(byRank[:]...)
}

// View renders the palette's inner content — the input line plus the visible
// commands, windowed to the cursor. The owning picker wraps this in its usual
// overlay/list border (the same way it draws its filter overlays). width
// truncates long rows; maxRows is the inner content height available (the input
// line consumes one row, the rest show commands + category headers).
//
// Category headers always render (even while filtering), so each section keeps
// its title; they are themselves display rows, so windowing is done over the
// combined header+command line list — otherwise many categories would push the
// block past its fixed-height box.
func (p *Palette) View(width, maxRows int) string {
	maxRows = max(1, maxRows)
	p.rows = maxRows - 1 // reserve one row for the input line

	input := string(p.input)
	if budget := width - 3; budget > 0 && lipgloss.Width(input) > budget {
		// Show the end of long queries so the editing cursor stays visible.
		start := len(p.input)
		for cells := 0; start > 0; start-- {
			cells += lipgloss.Width(string(p.input[start-1]))
			if cells > budget-1 {
				break
			}
		}
		input = "…" + string(p.input[start:])
	}
	prompt := TitleStyle.Render(":") + " " + input + SelectedStyle.Render("▏")
	lines := []string{paletteTruncate(prompt, width)}
	if p.rows == 0 {
		return lines[0]
	}

	if len(p.filtered) == 0 {
		lines = append(lines, FaintStyle.Render("  no matching commands"))
		return strings.Join(lines, "\n")
	}

	type paletteRow struct {
		header   bool
		text     string
		selected bool
	}
	var rows []paletteRow
	cmdRow := make([]int, len(p.filtered)) // command index → row index
	lastCat := ""
	for i, c := range p.filtered {
		if c.Category != "" && c.Category != lastCat {
			lastCat = c.Category
			rows = append(rows, paletteRow{header: true, text: c.Category})
		}
		cmdRow[i] = len(rows)
		title := c.Title
		if width > 0 {
			title = paletteTruncate(title, width-4)
		}
		rows = append(rows, paletteRow{text: title, selected: i == p.cursor})
	}

	curRow := 0
	if p.cursor >= 0 && p.cursor < len(cmdRow) {
		curRow = cmdRow[p.cursor]
	}
	top, vis := paletteWindow(curRow, p.rows, len(rows))
	for ri := top; ri < top+vis; ri++ {
		r := rows[ri]
		switch {
		case r.header:
			lines = append(lines, FaintStyle.Render(" "+r.text))
		case r.selected:
			lines = append(lines, SelectedStyle.Render(CursorGlyph+r.text))
		default:
			lines = append(lines, "  "+r.text)
		}
	}
	return strings.Join(lines, "\n")
}

// paletteWindow returns the top index and visible count for a cursor within
// total, keeping the cursor on-screen (mirrors the lists' fixScroll behavior).
func paletteWindow(cursor, maxRows, total int) (top, vis int) {
	if total <= maxRows {
		return 0, total
	}
	top = cursor - maxRows/2
	if top < 0 {
		top = 0
	}
	if top+maxRows > total {
		top = total - maxRows
	}
	if top < 0 {
		top = 0
	}
	return top, maxRows
}

// paletteTruncate crops a plain (unstyled) string to width display cells.
func paletteTruncate(s string, width int) string {
	if width <= 0 {
		return s
	}
	return lipgloss.NewStyle().MaxWidth(width).Render(s)
}

// ':' is literal while editing a search/filter. Ctrl+P gives those editors a
// way into the same command screen without destroying their draft.
func opensCommands(key tea.KeyMsg, editing bool) bool {
	return key.Type == tea.KeyCtrlP || (!editing && !key.Paste && key.String() == ":")
}

func choiceLabel(name string, active bool) string {
	if active {
		return "● " + name
	}
	return name
}

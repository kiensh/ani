package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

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

// Screen is the command-mode frame for all three pickers. Only the scope,
// selected item, available commands and preview content are source-specific.
// Dimensions passed to preview exclude its border. On narrow terminals the
// preview sits below the commands; short windows prioritize the commands.
func (p *Palette) Screen(width, height int, scope, selected string, preview func(int, int) string) string {
	if width < 1 || height < 1 {
		return "Commands"
	}
	if height < 7 || width < 8 {
		return lipgloss.NewStyle().MaxWidth(width).MaxHeight(height).Render(p.View(width, height))
	}
	selected = strings.Join(strings.Fields(selected), " ") // keep the context on its reserved line
	if selected == "" {
		selected = "—"
	}
	header := paletteTruncate(HeaderStyle.Render("Commands")+FaintStyle.Render("  ·  "+scope), width)
	context := paletteTruncate(TitleStyle.Render("Selected: ")+selected, width)
	footer := "Type to filter · ↑/↓ select · Enter run · Esc close"
	if width < lipgloss.Width(footer)+1 {
		footer = "↑/↓ · Enter run · Esc close"
	}
	if width < lipgloss.Width(footer)+1 {
		footer = "Enter run · Esc close"
	}
	boxH := height - 3 // heading, selection, footer
	leftW, leftH := width-2, boxH-2
	rightW, rightH := 0, 0
	wide := width >= 66
	if wide {
		leftW = min(54, width*47/100-2)
		rightW, rightH = width-leftW-4, leftH
	} else if height >= 18 {
		rightW, rightH = width-2, min(8, (boxH-4)/3)
		leftH -= rightH + 2
	}
	box := func(style lipgloss.Style, content string, w, h int) string {
		return style.Width(w).Render(fitPaneHeight(paletteTruncate(content, w), h))
	}
	panes := box(OverlayBorderStyle, p.View(leftW, leftH), leftW, leftH)
	if rightW > 0 && rightH > 0 {
		body := FaintStyle.Render("No item selected")
		if preview != nil {
			body = preview(rightW, rightH)
		}
		right := box(PreviewBorderStyle, body, rightW, rightH)
		if wide {
			panes = lipgloss.JoinHorizontal(lipgloss.Top, panes, right)
		} else {
			panes += "\n" + right
		}
	}
	return strings.Join([]string{header, context, panes, paletteTruncate(HelpStyle.Render(footer), width)}, "\n")
}

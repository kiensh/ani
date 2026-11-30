package tui

import (
	"fmt"
	"strings"

	"ani/internal/ui"
	"github.com/charmbracelet/lipgloss"
)

// A detailCard describes the focused title, not a set of pre-laid-out rows.
// Pickers supply the facts they know; cards in browse and command mode use the
// same colors, order, wrapping and survival priorities. Empty fields take no room.
type detailCard struct {
	poster, title, episode string
	status                 []string // independent account facts, in reading order
	progress               string   // supplemental when it can't share the status line
	score                  detailScore
	genres, studios        string
	release                detailRelease
	related, overview      string
	posterNote, note       string
}

type detailScore struct {
	average                 float64
	personal, rank, members int
}

// Stats share one clipped score-colored row unless the user's rating needs
// that space. In that case the separate rank/members row drops first.
func (s detailScore) text() (score, stats string) {
	if s.average > 0 {
		score = fmt.Sprintf("★ %.2f", s.average)
		if s.personal > 0 {
			score += fmt.Sprintf(" (your: %d)", s.personal)
		}
	} else if s.personal > 0 {
		score = fmt.Sprintf("your: %d", s.personal)
	}
	var parts []string
	if s.rank > 0 {
		parts = append(parts, fmt.Sprintf("rank #%d", s.rank))
	}
	if s.members > 0 {
		parts = append(parts, ui.HumanCount(s.members)+" users")
	}
	stats = strings.Join(parts, " · ")
	if s.personal == 0 && score != "" && stats != "" {
		return score + " · " + stats, ""
	}
	return score, stats
}

type detailRelease struct {
	season, kind  string
	year, minutes int
}

func (r detailRelease) text() string {
	var parts []string
	if r.season != "" {
		season := "Season: " + r.season
		if r.kind != "" {
			season += "  (" + r.kind + ")"
		}
		parts = append(parts, season)
	} else if r.kind != "" {
		parts = append(parts, "Type: "+r.kind)
	}
	if r.year > 0 {
		parts = append(parts, fmt.Sprint(r.year))
	}
	if r.minutes > 0 {
		parts = append(parts, fmt.Sprintf("%d min", r.minutes))
	}
	return strings.Join(parts, " · ")
}

// Leave room for a title and account facts when requesting or displaying art.
const detailCardTextRows = 4

func (c detailCard) render(width, height int) string {
	if width < 1 || height < 1 {
		return ""
	}
	var lines []string
	// A cover is one indivisible block. In particular Kitty anchors images to
	// exact placeholder cells and combining marks: never wrap, clip or restyle
	// them. Use the actual image size and reserve four rows for the title/status.
	if c.poster != "" && lipgloss.Height(c.poster)+detailCardTextRows <= height && lipgloss.Width(c.poster) <= width {
		lines = strings.Split(c.poster+"\x1b[0m", "\n")
	}
	budget := height - len(lines)
	type row struct {
		text     string
		priority int
	}
	var rows []row
	add := func(text string, style lipgloss.Style, priority int) {
		if text == "" {
			return
		}
		style = style.MaxWidth(width) // clip by cells, preserving wide glyphs and badge SGR
		for i, line := range strings.Split(text, "\n") {
			if i == budget { // even a synopsis with the whole pane to itself can't show more
				break
			}
			p := priority
			if i > 0 {
				p -= 5 // drop continuations before their first line
			}
			rows = append(rows, row{style.Render(line), p})
		}
	}

	add(wrapTwoLines(c.title, width), TitleStyle, 100)
	const accountPriority = 110 // even a wrapped yes/no outranks the title
	status := strings.Join(c.status, " · ")
	if c.progress != "" && status != "" && lipgloss.Width(c.progress)+2+lipgloss.Width(status) <= width {
		add(c.progress+"  "+status, ProgressStyle, accountPriority)
	} else {
		if lipgloss.Width(status) <= width {
			add(status, ProgressStyle, accountPriority)
		} else {
			for _, fact := range c.status {
				if lipgloss.Width(fact) > width {
					// Wrap a long account label instead of clipping the answer.
					// Width (unlike the plain-text wrap helper) respects badge SGR.
					fact = lipgloss.NewStyle().Width(width).Render(fact)
				}
				add(fact, ProgressStyle, accountPriority)
			}
		}
		add(wrap(c.progress, width), ProgressStyle, 90)
	}
	add(c.episode, TitleStyle, 90)
	score, stats := c.score.text()
	add(score, ScoreStyle, 64)
	add(stats, ScoreStyle, 20)
	if c.genres != "" {
		add(wrapTwoLines("Genres: "+c.genres, width), GenresStyle, 40)
	}
	if c.studios != "" {
		add(wrapTwoLines("Studios: "+c.studios, width), StudiosStyle, 60)
	}
	add(wrap(c.release.text(), width), FaintStyle, 50)
	add(c.related, FaintStyle, 45)
	add(wrap(c.overview, width), lipgloss.NewStyle(), 30)
	add(c.posterNote, FaintStyle, 15)
	add(c.note, FaintStyle, 15)

	// Drop whole lines, not the tail of the card. On ties keep earlier lines
	// (notably the start of the synopsis); don't change the visible order.
	for len(rows) > budget {
		worst := len(rows) - 1
		for i, r := range rows {
			if r.priority <= rows[worst].priority {
				worst = i
			}
		}
		rows = append(rows[:worst], rows[worst+1:]...)
	}
	for _, r := range rows {
		lines = append(lines, r.text)
	}
	return fitPaneHeight(strings.Join(lines, "\n"), height)
}

package tui

import (
	"fmt"
	"time"

	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// RunCompletedPrompt asks whether to set the whole anime's MAL status to completed.
func RunCompletedPrompt(animeTitle string) (bool, error) {
	return (&completedPrompt{title: animeTitle, question: "Mark as completed on MAL?"}).run()
}

// RunWatchedPrompt uses the same terminal dialog after a qualifying Trakt playback.
// An affirmative answer is permission to send the update, not a successful write.
func RunWatchedPrompt(t trakt.Title, ep *trakt.Episode, exitPercent int) (bool, error) {
	return watchedPrompt(t, ep, exitPercent).run()
}

func watchedPrompt(t trakt.Title, ep *trakt.Episode, exitPercent int) *completedPrompt {
	question, effect := "Mark as watched on Trakt?", "Remove from My Watchlist if listed."
	if ep != nil {
		question = fmt.Sprintf("Mark S%02dE%02d as watched on Trakt?", ep.Season, ep.Number)
		effect = "Mark only this episode."
	}
	return &completedPrompt{title: movieTitleLabel(t), question: question, detail: fmt.Sprintf("Closed at %d%%. %s", exitPercent, effect)}
}

func (m *completedPrompt) run() (bool, error) {
	p := tea.NewProgram(m, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		return false, err
	}
	return m.result, nil
}

// completed-prompt phases.
type completedPhase int

const (
	phaseConfirm completedPhase = iota
	phaseDone                   // green success flash; auto-closes after SuccessFlashHold
)

// completedPrompt is a two-phase centered modal: confirm, then a green success
// flash. result is the user's decision (yes/no); the success phase is only
// reached on yes.
type completedPrompt struct {
	title, question, detail string
	phase                   completedPhase
	result                  bool // user said yes; the caller performs the write

	width, height int
}

// successTickMsg fires after the success flash has held long enough.
type successTickMsg struct{}

func (m *completedPrompt) Init() tea.Cmd { return nil }

func (m *completedPrompt) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case successTickMsg:
		// Flash held long enough — close.
		return m, tea.Quit
	case tea.KeyMsg:
		if m.phase == phaseDone {
			// Any key during the flash dismisses it immediately.
			return m, tea.Quit
		}
		switch msg.String() {
		case "y", "Y", "enter":
			m.result = true
			m.phase = phaseDone
			return m, tea.Tick(SuccessFlashHold, func(time.Time) tea.Msg { return successTickMsg{} })
		case "n", "N", "esc", "q", "ctrl+c":
			// No / cancel: do NOT mark completed (cancel ≠ yes here).
			m.result = false
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *completedPrompt) View() string {
	width := 54
	if m.width > 0 {
		width = clamp(m.width-6, 1, width)
	}
	if m.phase == phaseDone {
		// This acknowledges the decision, not a remote write.
		return m.center(SuccessStyle.Render(wrap("✓ Confirmed: "+m.title, width)))
	}
	lines := []string{HeaderStyle.Render(wrap(m.question, width)), "", wrapTwoLines(m.title, width)}
	if m.detail != "" {
		lines = append(lines, FaintStyle.Render(wrap(m.detail, width)))
	}
	lines = append(lines, "", wrap("[Y / Enter] Yes     [N / Esc] No", width))
	body := ModalBorderStyle.Render(lipgloss.JoinVertical(lipgloss.Center, lines...))
	return m.center(body)
}

// center places a modal box in the middle of the terminal (best-effort when the
// dimensions aren't known yet).
func (m *completedPrompt) center(box string) string {
	if m.width == 0 || m.height == 0 {
		return lipgloss.NewStyle().MarginTop(2).Render(box)
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

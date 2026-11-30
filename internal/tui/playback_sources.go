package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// ChoosePlaybackSource prompts only after Play when no unique provider page
// has been verified. Returns a provider row index, or -1 to keep browsing.
func ChoosePlaybackSource(subject string, sources []string) (int, error) {
	if len(sources) == 0 {
		return -1, nil
	}
	m := &playbackSources{subject: subject, sources: sources, chosen: -1}
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return m.chosen, err
}

type playbackSources struct {
	subject       string
	sources       []string
	cursor        int // row zero is Back; repeated Enter never silently picks the first page
	chosen        int
	width, height int
}

func (*playbackSources) Init() tea.Cmd { return nil }

func (m *playbackSources) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyMsg:
		if pos, ok := moveList(msg.String(), m.cursor, len(m.sources)+1, layoutBrowser(m.width, m.height).pageSize()); ok {
			m.cursor = pos
			return m, nil
		}
		switch msg.String() {
		case "esc", "q", "ctrl+c":
			m.chosen = -1
			return m, tea.Quit
		case "enter":
			m.chosen = m.cursor - 1
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *playbackSources) View() string { return renderBrowser(m.width, m.height, m) }

func (m *playbackSources) browserPage(l browserLayout) browserPage {
	return browserPage{source: MediaMovies, provider: "FlixHQ", summary: "Choose a FlixHQ playback source", badges: "Trakt selection: " + m.subject,
		list: browserList{title: TitleStyle.Render("Playback sources"), count: len(m.sources) + 1, cursor: m.cursor, row: func(i int) string {
			if i == 0 {
				return "Back without playing"
			}
			return m.sources[i-1]
		}},
		preview: detailCard{title: m.subject, overview: "No verified match. Choose a page only if you recognize it. This choice is for playback only; it does not change your Trakt selection."}.render(l.detailW, l.detailH), help: "j/k move  Enter confirm  Esc back"}
}

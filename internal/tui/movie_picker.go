package tui

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
)

// MovieCatalog is deliberately separate from MAL: even a numeric film title is a search.
type MovieCatalog interface {
	RecentReleases(context.Context) ([]trakt.Title, error)
	SearchTitles(context.Context, string) ([]trakt.Title, error)
	Episodes(context.Context, trakt.Title) ([]trakt.Episode, error)
}

type movieStage int

const (
	movieSearch movieStage = iota
	movieTitles
	movieSeasons
	movieEpisodes
)

type movieLoaded struct {
	id       int
	titles   []trakt.Title
	episodes []trakt.Episode
	resume   *movieHistoryStatus // In Progress only; navigation and preview share one read
	err      error
}

// MovieState retains navigation (not account credentials, modals, or pending
// commands) when the user switches sources. Its zero value starts a new session.
type MovieState struct {
	visited, initial bool
	stage            movieStage
	view             movieView
	home             movieListing // return address for searches
	shelfStale       bool         // reload when returning from an episode after a write
	query            []rune
	titles           []trakt.Title
	seasons          []int
	bySeason         map[int][]trakt.Episode
	cursor           [4]int
	top              [4]int         // keep Anime's scroll margin for each level of navigation
	frames           posterFrames   // bounded public artwork only; survives Tab away and back
	details          []previewEntry // public summaries, including poster URLs for initially sparse rows
}

type moviePicker struct {
	*MovieState
	catalog       MovieCatalog
	account       MovieAccount
	openURL       func(string) error
	connected     bool
	dialog        movieAccountDialog
	track         *movieTrackForm
	actionMenu    *listMenu // Space: just this selection's title actions
	palette       Palette
	preview       moviePreview
	posterQueue   posterQueue
	status        movieStatus // session-only Trakt evidence, never restored with navigation
	editing       bool
	request       int
	cancel        context.CancelFunc
	problem       string
	notice        string
	source        MediaSource
	play          bool
	subPrompt     *movieSubtitleInput
	subtitleFile  string // one playback only; never sent to a provider or Trakt
	width, height int
}

func newMoviePicker(query string, catalog MovieCatalog, account MovieAccount, openURL func(string) error, state *MovieState) *moviePicker {
	if state == nil {
		state = &MovieState{}
	}
	m := &moviePicker{MovieState: state, catalog: catalog, account: account, openURL: openURL}
	m.refreshAccount()
	if !state.visited {
		state.visited, state.initial = true, strings.TrimSpace(query) != ""
		if state.initial {
			state.stage, state.view, state.query = movieSearch, movieResults, []rune(query)
		} else {
			state.stage, state.view = movieTitles, movieWatchlist
		}
		if !m.connected {
			m.offerLogin()
		}
	} else if !m.connected {
		m.forgetAccountShelves() // signed out while browsing the other source
	}
	return m
}

// MoviePlaybackResult reports what the playback policy actually did. A player
// exit alone proves nothing about history. An uncertain write requires fresh
// shelf reads but is not a reason to advance to another episode.
type MoviePlaybackResult struct {
	Notice           string
	HistoryConfirmed bool
	Next             *trakt.Episode
	WriteUncertain   bool
}

// RunMoviePicker releases the terminal before resolving and playing a selection.
func RunMoviePicker(query string, catalog MovieCatalog, play func(trakt.Title, *trakt.Episode, string) (MoviePlaybackResult, error), account MovieAccount, openURL func(string) error, state *MovieState) (MediaSource, error) {
	m := newMoviePicker(query, catalog, account, openURL, state)
	defer m.stopLoad()
	defer m.stopPreview()
	for {
		_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
		m.stopPosterJobs() // no poster workers during playback or after leaving this source
		if err != nil {
			return "", err
		}
		if !m.play {
			return m.source, nil
		}
		var episode *trakt.Episode
		if m.stage == movieEpisodes {
			e := m.episodes()[m.cursor[movieEpisodes]]
			episode = &e
		}
		subtitleFile := m.subtitleFile
		m.subtitleFile = ""
		result, err := play(m.titles[m.cursor[movieTitles]], episode, subtitleFile)
		m.afterPlayback(result, err)
	}
}

func (m *moviePicker) afterPlayback(result MoviePlaybackResult, err error) {
	m.play = false
	m.resumeAccount()
	m.applyPlaybackResult(result, err)
}

func (m *moviePicker) applyPlaybackResult(result MoviePlaybackResult, err error) {
	if m.connected && (result.HistoryConfirmed || result.WriteUncertain) {
		m.invalidateAccountShelves()
		if m.stage == movieEpisodes && result.HistoryConfirmed && result.Next != nil {
			m.selectNextEpisode(*result.Next)
		}
	}
	m.notice, m.problem = result.Notice, ""
	if err != nil {
		m.problem = err.Error() // can coexist with a confirmed history write
	}
}

// Only navigate the open show's own catalog. An absent, renumbered, or
// conflicting episode is not a reason to guess, synthesize a row, or autoplay.
func (m *moviePicker) selectNextEpisode(next trakt.Episode) {
	t, ok := m.focusedMovie()
	if !ok || t.Kind != "series" || t.ID <= 0 || next.ID <= 0 || next.Season < 0 || next.Number < 1 {
		return
	}
	season := slices.Index(m.seasons, next.Season)
	if season < 0 {
		return
	}
	episodes := m.bySeason[next.Season]
	for i, e := range episodes {
		if e.ID == next.ID && e.Season == next.Season && e.Number == next.Number {
			m.stage, m.cursor[movieSeasons], m.cursor[movieEpisodes] = movieEpisodes, season, i
			return
		}
	}
}

func (m *moviePicker) Init() tea.Cmd {
	// A query passed with --movies still runs, but only after the user has
	// acted on the optional first-entry prompt. Returning from mpv never reruns it.
	if m.dialog.mode != movieAccountClosed || m.cancel != nil {
		return nil
	}
	if m.initial {
		m.initial = false
		return m.load()
	}
	if m.stage == movieTitles && m.view != movieResults && (m.titles == nil || m.shelfStale) {
		return m.loadBrowse()
	}
	return nil
}

func (m *moviePicker) stopLoad() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

func (m *moviePicker) beginRequest() (context.Context, int) {
	m.stopLoad()
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.request++
	// The initiating action owns the feedback: automatic shelf reloads must
	// not erase a just-returned playback notice or a partial success/error.
	return ctx, m.request
}

func (m *moviePicker) load() tea.Cmd {
	ctx, id := m.beginRequest()
	if m.stage == movieSearch {
		query := strings.TrimSpace(string(m.query))
		return func() tea.Msg {
			titles, err := m.catalog.SearchTitles(ctx, query)
			return movieLoaded{id: id, titles: titles, err: err}
		}
	}
	title := m.titles[m.cursor[movieTitles]]
	a := m.account
	resume := m.view == movieInProgress && m.connected && a != nil
	if resume {
		m.expireStatus() // don't navigate on a preview that expired while idle
	}
	status, cached := m.status.history[previewKey(title)]
	return func() tea.Msg {
		episodes, err := m.catalog.Episodes(ctx, title)
		msg := movieLoaded{id: id, episodes: episodes, err: err}
		if resume && len(episodes) > 0 && err == nil && ctx.Err() == nil {
			if !cached || status.retryDue() {
				status = readSeriesStatus(ctx, a, title)
			}
			msg.resume = &status
		}
		return msg
	}
}

func (m *moviePicker) loaded(msg movieLoaded) {
	if msg.id != m.request || m.cancel == nil { // escaped or superseded request
		return
	}
	m.stopLoad()
	if msg.err != nil {
		m.problem = msg.err.Error()
		return
	}
	if m.stage == movieSearch {
		if len(msg.titles) == 0 {
			m.problem = "No matching movies or series. Try another title."
			return
		}
		m.titles, m.cursor[movieTitles], m.stage, m.view = msg.titles, 0, movieTitles, movieResults
		m.editing = false
		return
	}
	if len(msg.episodes) == 0 {
		m.problem = "No episodes listed for this series."
		return
	}
	m.bySeason = make(map[int][]trakt.Episode)
	m.seasons = nil
	for _, ep := range msg.episodes {
		if _, exists := m.bySeason[ep.Season]; !exists {
			m.seasons = append(m.seasons, ep.Season)
		}
		m.bySeason[ep.Season] = append(m.bySeason[ep.Season], ep)
	}
	slices.Sort(m.seasons)
	for _, eps := range m.bySeason {
		slices.SortStableFunc(eps, func(a, b trakt.Episode) int { return a.Number - b.Number })
	}
	m.cursor[movieSeasons], m.stage = 0, movieSeasons
	if msg.resume != nil && m.connected && m.view == movieInProgress {
		m.status.rememberHistory(previewKey(m.titles[m.cursor[movieTitles]]), *msg.resume)
		if next := msg.resume.progress.Next; next != nil && next.Season > 0 {
			m.selectNextEpisode(*next)
		}
	}
}

func (m *moviePicker) episodes() []trakt.Episode {
	return m.bySeason[m.seasons[m.cursor[movieSeasons]]]
}

func (m *moviePicker) rowCount() int {
	switch m.stage {
	case movieTitles:
		return len(m.titles)
	case movieSeasons:
		return len(m.seasons)
	case movieEpisodes:
		return len(m.episodes())
	}
	return 0
}

func (m *moviePicker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	return m.updateWithPreview(msg)
}

func (m *moviePicker) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case movieBrowseLoaded:
		m.loadedBrowse(msg)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case movieLoaded:
		m.loaded(msg)
	case traktWriteMsg:
		return m, m.savedTrack(msg)
	case movieDevicePromptMsg:
		return m, m.showDevicePrompt(msg)
	case movieBrowserMsg:
		if m.awaitingLogin(msg.id) {
			m.dialog.browserFailed = msg.err != nil
		}
	case movieAccountDoneMsg:
		return m, m.accountDone(msg)
	case tea.KeyMsg:
		key := msg.String()
		if m.subPrompt != nil {
			return m, m.subtitleKey(msg)
		}
		if m.palette.Active() {
			if _, selected := m.palette.HandleKey(msg); selected {
				return m, m.applyMovieCommand(m.palette.Selected().Intent)
			}
			return m, nil
		}
		if m.actionMenu != nil {
			return m, m.titleActionKey(msg)
		}
		if key == "tab" {
			return m, m.leave(MediaAnime)
		}
		if key == "ctrl+c" {
			return m, m.leave("")
		}
		typing := m.stage == movieSearch && m.editing && m.dialog.mode == movieAccountClosed && m.cancel == nil
		// Keep confirmation and in-flight writes modal. The optional welcome
		// still offers commands so it never traps a source switch.
		if m.track == nil && (m.dialog.mode == movieAccountClosed || m.dialog.mode == movieAccountOffer) && opensCommands(msg, typing) {
			m.palette.Open(m.movieCommands())
			return m, nil
		}
		if m.dialog.mode != movieAccountClosed {
			return m, m.accountKey(key)
		}
		if m.track != nil {
			return m, m.trackKey(key)
		}
		if key == "q" && m.stage != movieSearch {
			return m, m.leave("")
		}
		// A slow or unavailable shelf must never block switching views or
		// starting a title search. The new request invalidates late responses.
		if key == "/" && m.stage != movieSearch {
			return m, m.startSearch()
		}
		if key == "v" && m.stage == movieTitles {
			return m, m.toggleView()
		}
		if m.cancel != nil {
			if key == "esc" {
				m.stopLoad()
			}
			return m, nil
		}
		m.problem, m.notice = "", ""
		if key == "esc" {
			switch m.stage {
			case movieSearch, movieTitles:
				if m.stage == movieSearch || m.view == movieResults {
					return m, m.returnHome()
				}
				if m.view != movieWatchlist {
					return m, m.showView(movieWatchlist)
				}
				return m, m.leave("")
			default:
				m.stage--
				if m.stage == movieTitles && m.shelfStale {
					return m, m.loadBrowse()
				}
			}
			return m, nil
		}
		if key == "L" && !typing {
			return m, m.startLogin()
		}
		if m.stage == movieSearch {
			if key == "/" && !m.editing {
				m.editing = true
				return m, nil
			}
			switch key {
			case "enter":
				if strings.TrimSpace(string(m.query)) != "" {
					return m, m.load()
				}
			case "ctrl+u":
				m.query = nil
			case "backspace":
				if len(m.query) > 0 {
					m.query = m.query[:len(m.query)-1]
				}
			default:
				if msg.Type == tea.KeySpace {
					m.editing = true
					m.query = append(m.query, ' ')
				} else if msg.Type == tea.KeyRunes && !msg.Alt {
					for _, r := range msg.Runes {
						if unicode.IsPrint(r) {
							m.editing = true
							m.query = append(m.query, r)
						}
					}
				}
			}
			return m, nil
		}
		if key == "r" && m.stage == movieTitles && m.view != movieResults {
			m.resetStatus()
			return m, m.loadBrowse()
		}
		pos := &m.cursor[m.stage]
		last := m.rowCount() - 1
		if last < 0 {
			return m, nil
		}
		page := layoutBrowser(m.width, m.height).pageSize()
		if next, ok := moveList(key, *pos, last+1, page); ok {
			*pos = next
			m.top[m.stage] = clampTop(next, m.top[m.stage], page, last+1)
			return m, nil
		}
		switch key {
		case " ":
			m.openTitleActionMenu()
		case "s":
			m.openSubtitleInput()
		case "m", "w":
			return m, m.openTrackForm(key == "w")
		case "enter":
			switch m.stage {
			case movieTitles:
				if m.titles[*pos].Kind == "series" {
					return m, m.load()
				}
			case movieSeasons:
				m.cursor[movieEpisodes], m.stage = 0, movieEpisodes
				return m, nil
			}
			m.play = true
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *moviePicker) leave(source MediaSource) tea.Cmd {
	if m.track != nil && m.track.saving {
		// Cancellation doesn't prove the server didn't receive the write.
		m.resetStatus()
		m.invalidateAccountShelves()
	}
	m.stopLoad()
	m.source, m.play = source, false
	return tea.Quit
}

func (m *moviePicker) movieCommands() []Command {
	cmds := append(mediaSourceCommands(MediaMovies), m.titleActions()...)
	cmds = append(cmds,
		Command{Category: "View", Title: choiceLabel(movieWatchlist.label(), m.view == movieWatchlist), Intent: "view:watchlist", Keywords: "trakt home saved queue"},
		Command{Category: "View", Title: choiceLabel(movieRecent.label(), m.view == movieRecent), Intent: "view:recent", Keywords: "browse latest movies series"},
		Command{Category: "View", Title: choiceLabel(movieWatched.label(), m.view == movieWatched), Intent: "view:watched", Keywords: "trakt watched films history"},
		Command{Category: "View", Title: choiceLabel(movieInProgress.label(), m.view == movieInProgress), Intent: "view:in-progress", Keywords: "trakt continue started shows series"},
	)
	if m.canAttachSubtitle() {
		cmds = append(cmds, Command{Category: "Playback", Title: "Play with subtitle file…", Intent: "play:subtitle", Keywords: "captions English local srt vtt ass ssa"})
	}
	login := "Connect Trakt"
	if m.connected {
		login = "Reauthorize Trakt"
	}
	cmds = append(cmds, Command{Category: "Account", Title: login, Intent: "trakt:login", Keywords: "connect sign in login device code"})
	if m.connected {
		cmds = append(cmds, Command{Category: "Account", Title: "Disconnect Trakt", Intent: "trakt:logout", Keywords: "logout sign out forget account"})
	}
	cmds = append(cmds, Command{Category: "Navigation", Title: "Quit", Intent: "quit", Keywords: "exit"})
	return cmds
}

func (m *moviePicker) applyMovieCommand(intent string) tea.Cmd {
	switch intent {
	case "quit":
		return m.leave("")
	case "trakt:add-watchlist":
		return m.openTrackForm(true)
	case "trakt:mark-watched":
		return m.openTrackForm(false)
	case "play:subtitle":
		m.openSubtitleInput()
	case "source:anime":
		return m.leave(MediaAnime)
	case "view:recent", "view:watchlist", "view:watched", "view:in-progress":
		if m.dialog.mode == movieAccountDisconnecting || (m.track != nil && m.track.saving) {
			return nil // don't interrupt a write to start browsing
		}
		switch intent {
		case "view:recent":
			return m.showView(movieRecent)
		case "view:watched":
			return m.showView(movieWatched)
		case "view:in-progress":
			return m.showView(movieInProgress)
		default:
			return m.showView(movieWatchlist)
		}
	case "trakt:login":
		return m.startLogin()
	case "trakt:logout":
		if m.connected && m.dialog.mode != movieAccountDisconnecting && !(m.track != nil && m.track.saving) {
			m.stopLoad()
			m.track, m.problem, m.notice = nil, "", ""
			m.dialog = movieAccountDialog{mode: movieAccountConfirmLogout}
		}
	}
	return nil // selecting the current source leaves the picker in place
}

func (m *moviePicker) View() string { return renderBrowser(m.width, m.height, m) }

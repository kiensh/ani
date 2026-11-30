package tui

import (
	"context"
	"slices"
	"time"

	"ani/internal/trakt"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	moviePosterWindow  = 12 // nearest visible rows, not an entire account library
	moviePosterWorkers = 3
	moviePosterMemory  = 12 << 20
)

type posterKey struct {
	url        string
	cols, rows int
}
type posterFrame struct {
	upload [][]byte
	text   string
}

func (f posterFrame) bytes() int {
	n := len(f.text)
	for _, b := range f.upload {
		n += len(b)
	}
	return n
}

type posterItem struct {
	key   posterKey
	frame posterFrame
	retry time.Time
}

// Only reusable public artwork is carried across Tab, never work in flight or
// user/account evidence. Raw images remain in the existing on-disk CDN cache.
type posterFrames []posterItem

func (s *posterFrames) find(k posterKey, touch bool) (posterItem, bool) {
	for i, it := range *s {
		if it.key == k {
			if !it.retry.IsZero() && !time.Now().Before(it.retry) {
				*s = slices.Delete(*s, i, i+1)
				break
			}
			if touch {
				copy((*s)[i:], (*s)[i+1:])
				(*s)[len(*s)-1] = it
			}
			return it, true
		}
	}
	return posterItem{}, false
}
func (s *posterFrames) put(it posterItem) {
	// Display once without retaining unusually large native uploads.
	if it.frame.bytes() > moviePosterMemory {
		return
	}
	*s = append(*s, it)
	total := 0
	for i := len(*s) - 1; i >= 0; i-- {
		total += (*s)[i].frame.bytes()
		if total > moviePosterMemory || len(*s)-i > 24 {
			*s = slices.Delete(*s, 0, i+1)
			break
		}
	}
}

type posterTask struct {
	cancel  context.CancelFunc
	stopped bool
}
type posterDone struct {
	task  *posterTask
	key   posterKey
	frame posterFrame
	err   error
}
type posterQueue struct {
	jobs      map[posterKey]*posterTask
	attempted map[posterKey]bool // don't churn through evicted neighbors in the same window
	displayed posterKey
	prepare   func(context.Context, posterKey) (posterFrame, error) // nil uses production renderer
}

func prepareMoviePoster(ctx context.Context, key posterKey) (posterFrame, error) {
	data, err := fetchMoviePoster(ctx, key.url)
	if err != nil {
		return posterFrame{}, err
	}
	u, text, err := renderMoviePoster(ctx, data, key.cols, key.rows)
	return posterFrame{u, text}, err
}

// Collect the same viewport the shared list actually draws. The first key is
// always reserved for focus (possibly empty); duplicate posters share one job.
func (m *moviePicker) posterTargets() (keys []posterKey) {
	p := &m.preview
	t, ok := m.focusedMovie()
	if !ok || p.focus.title != previewKey(t) || p.focus.rows <= 0 || p.focus.cols <= 0 {
		return nil
	}
	keyFor := func(t trakt.Title) posterKey {
		u := t.PosterURL
		if u == "" {
			for _, e := range m.details {
				if e.title == previewKey(t) {
					u = e.details.PosterURL
					break
				}
			}
		}
		if !trakt.ValidPosterURL(u) {
			return posterKey{}
		}
		return posterKey{u, p.focus.cols, p.focus.rows}
	}
	keys = append(keys, keyFor(t))
	if m.stage != movieTitles || m.palette.Active() || m.actionMenu != nil || m.cancel != nil {
		return keys
	}
	pos := m.cursor[movieTitles]
	top, end := layoutBrowser(m.width, m.height).visibleRows(pos, m.top[movieTitles], len(m.titles))
	for d := 1; len(keys) < moviePosterWindow && (pos+d < end || pos-d >= top); d++ {
		for _, i := range [2]int{pos + d, pos - d} {
			if i < top || i >= end || len(keys) >= moviePosterWindow {
				continue
			}
			k := keyFor(m.titles[i])
			if k.url != "" && !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

func (m *moviePicker) stopPosterJobs() {
	q := &m.posterQueue
	for _, j := range q.jobs {
		j.cancel()
	}
	q.jobs = nil
	q.attempted = nil
	q.displayed = posterKey{}
}
func (m *moviePicker) showPoster(key posterKey, frame posterFrame, failed bool) {
	q := &m.posterQueue
	if q.displayed == key {
		return
	}
	q.displayed = key
	m.preview.art, m.preview.posterFailed = frame.text, failed
	// Pre-rendered neighbors never upload to the terminal until selected.
	if len(frame.upload) > 0 {
		WriteUpload(frame.upload)
	}
}

func (m *moviePicker) syncPosters() tea.Cmd {
	keys := m.posterTargets()
	q := &m.posterQueue
	if len(keys) == 0 && len(q.jobs) == 0 && len(q.attempted) == 0 {
		return nil
	}
	if q.jobs == nil {
		q.jobs = make(map[posterKey]*posterTask)
		q.attempted = make(map[posterKey]bool)
	}
	// Keep canceled jobs in their slots until the workers actually exit.
	for k, j := range q.jobs {
		if !j.stopped && !slices.Contains(keys, k) {
			j.stopped = true
			j.cancel()
		}
	}
	for k := range q.attempted {
		if !slices.Contains(keys, k) {
			delete(q.attempted, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	if keys[0] != q.displayed {
		q.displayed = posterKey{}
		m.preview.art = ""
		m.preview.posterFailed = false
	}
	var cmds []tea.Cmd
	for i, k := range keys {
		if k.url == "" {
			continue
		}
		foreground := i == 0
		if it, ok := m.frames.find(k, foreground); ok {
			q.attempted[k] = true
			if foreground {
				m.showPoster(k, it.frame, !it.retry.IsZero())
			}
			continue
		}
		if (!foreground && q.attempted[k]) || (foreground && q.displayed == k && !m.preview.posterFailed) || q.jobs[k] != nil {
			continue
		}
		// Reserve a slot for a new selection, even if its URL hasn't arrived yet.
		neighbors := len(q.jobs)
		if q.jobs[keys[0]] != nil {
			neighbors--
		}
		if len(q.jobs) >= moviePosterWorkers || (!foreground && neighbors >= moviePosterWorkers-1) {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		j := &posterTask{cancel: cancel}
		q.jobs[k] = j
		q.attempted[k] = true
		prepare := q.prepare
		if prepare == nil {
			prepare = prepareMoviePoster
		}
		cmds = append(cmds, func() tea.Msg {
			if err := ctx.Err(); err != nil {
				return posterDone{task: j, key: k, err: err}
			}
			f, err := prepare(ctx, k)
			return posterDone{j, k, f, err}
		})
	}
	return tea.Batch(cmds...)
}

func (m *moviePicker) posterDone(msg posterDone) tea.Cmd {
	q := &m.posterQueue
	j := q.jobs[msg.key]
	if j == nil || j != msg.task {
		return nil
	}
	j.cancel()
	delete(q.jobs, msg.key)
	if !j.stopped {
		it := posterItem{key: msg.key, frame: msg.frame}
		if msg.err != nil {
			it.frame = posterFrame{}
			it.retry = time.Now().Add(20 * time.Second)
		}
		m.frames.put(it)
		if keys := m.posterTargets(); len(keys) > 0 && keys[0] == msg.key {
			q.displayed = posterKey{}
			m.showPoster(msg.key, it.frame, msg.err != nil)
		}
	} else {
		delete(q.attempted, msg.key)
	}
	return m.syncPosters()
}

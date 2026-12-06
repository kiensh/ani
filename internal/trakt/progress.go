package trakt

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// ShowProgress describes tracked episodes, not a whole-series watched flag.
// Aired and Completed exclude specials; the individual episode statuses include
// specials. Missing episodes (e.g. unaired/hidden) have no known status here.
type ShowProgress struct {
	Aired, Completed int
	Episodes         map[[2]int]bool // season, episode → explicitly completed
	Next             *Episode        // Trakt's verified next unwatched aired regular episode, if provided
	pendingRegular   bool            // The response still names a pending episode, possibly future/unlisted.
}

func (p ShowProgress) unwatchedEpisode(e *mediaEpisode) *Episode {
	if e == nil || e.Season == nil || *e.Season <= 0 || e.Number <= 0 || e.IDs.Trakt <= 0 || p.Completed >= p.Aired {
		return nil
	}
	if watched, listed := p.Episodes[[2]int{*e.Season, e.Number}]; !listed || watched {
		return nil
	}
	if !e.consistentWithAiredProgress() {
		return nil
	}
	return &Episode{*e.Season, e.Number, e.IDs.Trakt, displayText(e.Title)}
}

// Presence in aired progress is evidence of release. A missing optional date
// doesn't contradict it; an invalid or future air date does.
func (e mediaEpisode) consistentWithAiredProgress() bool {
	if e.FirstAired == "" {
		return true
	}
	at, err := time.Parse(time.RFC3339, e.FirstAired)
	return err == nil && !at.After(time.Now())
}

type progressRow struct {
	Aired, Completed *int
	Next             *mediaEpisode `json:"next_episode"`
	ResetAt          *time.Time    `json:"reset_at"`
	Seasons          []struct {
		Number, Aired, Completed *int
		Episodes                 []struct {
			Number    int
			Completed *bool
		}
	}
}

// WatchedProgress reads a preview snapshot; individual coordinates can be
// useful even when not all episodes were returned. This never authorizes cleanup.
func (c *Client) WatchedProgress(ctx context.Context, t Title) (ShowProgress, error) {
	return c.readProgress(ctx, t, false)
}

// https://github.com/trakt/trakt-api/blob/master/projects/api/src/contracts/shows/index.ts
// Only aired episodes contribute to this resource. Include hidden seasons so a
// hidden unwatched season doesn't turn into a completed show. For completion,
// exclude specials entirely and reconcile per-episode flags with every total.
func (c *Client) readProgress(ctx context.Context, t Title, verifyRegular bool) (ShowProgress, error) {
	if t.Kind != "series" || t.ID <= 0 {
		return ShowProgress{}, errors.New("Trakt: watched progress requires a confirmed series ID")
	}
	path := fmt.Sprintf("/shows/%d/progress/watched?hidden=true", t.ID)
	if !verifyRegular {
		path += "&specials=true&count_specials=false"
	}
	var row progressRow
	if err := c.do(ctx, http.MethodGet, path, nil, &row, true); err != nil {
		return ShowProgress{}, err
	}
	invalid := errors.New("Trakt: incomplete watched episode progress")
	if row.Aired == nil || row.Completed == nil || *row.Aired < 0 || *row.Completed < 0 || row.Seasons == nil {
		return ShowProgress{}, invalid
	}
	p := ShowProgress{Aired: *row.Aired, Completed: *row.Completed, Episodes: make(map[[2]int]bool)}
	seasons := make(map[int]bool)
	watched := 0
	for _, s := range row.Seasons {
		if s.Number == nil || *s.Number < 0 || seasons[*s.Number] {
			return ShowProgress{}, invalid
		}
		seasons[*s.Number] = true
		if verifyRegular && *s.Number == 0 {
			continue
		}
		if s.Episodes == nil {
			return ShowProgress{}, invalid
		}
		seasonWatched := 0
		for _, e := range s.Episodes {
			key := [2]int{*s.Number, e.Number}
			if _, duplicate := p.Episodes[key]; duplicate || e.Number <= 0 || e.Completed == nil {
				return ShowProgress{}, invalid
			}
			p.Episodes[key] = *e.Completed
			if *e.Completed {
				seasonWatched++
			}
		}
		if verifyRegular && (s.Aired == nil || *s.Aired != len(s.Episodes) || s.Completed == nil || *s.Completed != seasonWatched) {
			return ShowProgress{}, invalid
		}
		watched += seasonWatched
	}
	if verifyRegular && (p.Aired != len(p.Episodes) || p.Completed != watched) {
		return ShowProgress{}, invalid
	}
	if verifyRegular && row.ResetAt != nil {
		// History is lifetime, while reset progress is a new viewing cycle.
		// Don't equate an old confirmed play with completing this rewatch.
		return ShowProgress{}, errors.New("Trakt: rewatch progress cannot confirm first-play completion")
	}
	p.pendingRegular = row.Next != nil && (row.Next.Season == nil || *row.Next.Season != 0)
	p.Next = p.unwatchedEpisode(row.Next)
	return p, nil
}

// InProgress returns series from Trakt's authenticated Up Next shelf in server
// order. Unlike the watchlist, this shelf does not rely on manual membership.
// Per the sync contract, its total/page-count headers are placeholders; request
// even short pages until [] and never return a partial result after an error.
func (c *Client) InProgress(ctx context.Context) ([]Title, error) {
	var result []Title
	seen := make(map[int]bool)
	for page := 1; ; page++ {
		var rows []struct{ Show *mediaTitle }
		path := fmt.Sprintf("/sync/progress/up_next?extended=full&page=%d&limit=100", page)
		h, err := c.doWithHeaders(ctx, http.MethodGet, path, nil, &rows, true)
		if err != nil {
			return nil, err
		}
		if current := h.Get("X-Pagination-Page"); rows == nil || current != "" && current != strconv.Itoa(page) {
			return nil, errors.New("Trakt: invalid Up Next page")
		}
		if len(rows) == 0 {
			return result, nil
		}
		before := len(result)
		for _, row := range rows {
			t, ok := row.Show.title("series")
			if !ok {
				return nil, errors.New("Trakt: incomplete Up Next series")
			}
			if !seen[t.ID] {
				seen[t.ID] = true
				result = append(result, t)
			}
		}
		if len(result) == before {
			return nil, errors.New("Trakt: Up Next pagination did not advance")
		}
	}
}

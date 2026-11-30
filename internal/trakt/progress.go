package trakt

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// ShowProgress describes tracked episodes, not a whole-series watched flag.
// Aired and Completed exclude specials; the individual episode statuses include
// specials. Missing episodes (e.g. unaired/hidden) have no known status here.
type ShowProgress struct {
	Aired, Completed int
	Episodes         map[[2]int]bool // season, episode → explicitly completed
}

// WatchedProgress reads the authenticated Shows → Watched Progress resource
// (trakt.docs.apiary.io/#reference/shows/watched-progress) for one series.
// Don't treat omitted numbers, nulls or missing flags as zero.
func (c *Client) WatchedProgress(ctx context.Context, t Title) (ShowProgress, error) {
	if t.Kind != "series" || t.ID <= 0 {
		return ShowProgress{}, errors.New("Trakt: watched progress requires a confirmed series ID")
	}
	var row struct {
		Aired, Completed *int
		Seasons          []struct {
			Number   *int
			Episodes []struct {
				Number    int
				Completed *bool
			}
		}
	}
	path := fmt.Sprintf("/shows/%d/progress/watched?hidden=true&specials=true&count_specials=false", t.ID)
	if err := c.do(ctx, http.MethodGet, path, nil, &row, true); err != nil {
		return ShowProgress{}, err
	}
	invalid := errors.New("Trakt: incomplete watched episode progress")
	if row.Aired == nil || row.Completed == nil || *row.Aired < 0 || *row.Completed < 0 || row.Seasons == nil {
		return ShowProgress{}, invalid
	}
	p := ShowProgress{Aired: *row.Aired, Completed: *row.Completed, Episodes: make(map[[2]int]bool)}
	for _, s := range row.Seasons {
		if s.Number == nil || *s.Number < 0 || s.Episodes == nil {
			return ShowProgress{}, invalid
		}
		for _, e := range s.Episodes {
			key := [2]int{*s.Number, e.Number}
			if _, duplicate := p.Episodes[key]; duplicate || e.Number <= 0 || e.Completed == nil {
				return ShowProgress{}, invalid
			}
			p.Episodes[key] = *e.Completed
		}
	}
	return p, nil
}

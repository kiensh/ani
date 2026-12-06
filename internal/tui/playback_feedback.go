package tui

import (
	"fmt"
	"strings"

	"ani/internal/trakt"
)

// TraktPlaybackResult describes only acknowledged effects. The server can
// remove an item itself; lack of an explicit removal is not proof of membership.
// A later cleanup error is reported separately, alongside confirmed history.
func TraktPlaybackResult(t trakt.Title, ep *trakt.Episode, c trakt.Completion) MoviePlaybackResult {
	r := MoviePlaybackResult{HistoryConfirmed: c.HistoryConfirmed, WriteUncertain: c.WriteUncertain}
	if !c.HistoryConfirmed {
		return r
	}
	label := t.Name
	if ep != nil {
		label += fmt.Sprintf(" S%02dE%02d", ep.Season, ep.Number)
	}
	parts := []string{label + " is marked watched on Trakt."}
	if c.Removed {
		parts = append(parts, "Removed from My Watchlist.")
	}
	switch {
	case c.SeriesComplete:
		parts = append(parts, "Series complete.")
	case c.CaughtUp:
		parts = append(parts, "Caught up.")
	case c.Next != nil:
		r.Next = c.Next
		parts = append(parts, fmt.Sprintf("Next: S%02dE%02d.", c.Next.Season, c.Next.Number))
	}
	r.Notice = strings.Join(parts, " ")
	return r
}

package trakt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// Completion reports only verified state, including when a later step failed.
// Removed means this call explicitly deleted the item, not that Trakt kept it
// when false. CaughtUp is about aired regular episodes; SeriesComplete further
// requires an ended show and its entire regular catalog. Next is an unwatched,
// aired regular episode, not necessarily the one following the current play.
type Completion struct {
	HistoryConfirmed, Removed, CaughtUp, SeriesComplete bool
	Next                                                *Episode
	// A mutation may have taken effect but its result couldn't be verified.
	// Refresh account state; do not blindly retry the write.
	WriteUncertain bool
}

// CompletePlayback records at most the first play of an exact catalog movie or
// retained episode ID. Like MarkWatched, this isn't atomic against writes from
// other devices. Unlike the manual history-only methods, it reconciles the
// watchlist after confirming the account's play. It never adds a watchlist item.
func (c *Client) CompletePlayback(ctx context.Context, t Title, ep *Episode) (Completion, error) {
	var result Completion
	item := target{"movies", t.ID}
	switch {
	case t.ID > 0 && t.Kind == "movie" && ep == nil:
	case t.ID > 0 && t.Kind == "series" && ep != nil && ep.ID > 0 && ep.Season >= 0 && ep.Number > 0:
		item = target{"episodes", ep.ID}
	default:
		return result, errors.New("Trakt: completion requires an exact movie or series episode")
	}
	play, err := c.lastPlay(ctx, item)
	if err != nil {
		return result, err
	}
	if play == nil {
		if err := c.syncAdd(ctx, "/sync/history", item); err != nil {
			result.WriteUncertain = uncertainWrite(err)
			return result, err
		}
		// Counts are not an item identity. Read back the exact target after
		// an append (which Trakt itself may have removed from its watchlist).
		result.WriteUncertain = true
		play, err = c.lastPlay(ctx, item)
		if err != nil {
			return result, err
		}
		if play == nil {
			return result, errors.New("Trakt: history update not visible for this item")
		}
	}
	if ep != nil && (play.Show == nil || play.Show.IDs.Trakt != t.ID || play.Episode.Season == nil || *play.Episode.Season != ep.Season || play.Episode.Number != ep.Number) {
		return result, errors.New("Trakt: episode history does not confirm the selected series and coordinates")
	}
	result.HistoryConfirmed, result.WriteUncertain = true, false
	if ep != nil {
		if err := c.seriesCompletion(ctx, t, *ep, &result); err != nil || !result.SeriesComplete {
			return result, err
		}
		item = target{"shows", t.ID} // Watchlist only, never history.
	}
	result.Removed, err = c.removeListed(ctx, item)
	result.WriteUncertain = err != nil && uncertainWrite(err)
	return result, err
}

func uncertainWrite(err error) bool {
	var status *statusError
	// A rejected request did not commit. Treat transport errors, timeouts,
	// server errors and incomplete mutation acknowledgments conservatively.
	return !errors.As(err, &status) || status.StatusCode < 400 || status.StatusCode >= 500 || status.StatusCode == http.StatusRequestTimeout
}

func (c *Client) seriesCompletion(ctx context.Context, t Title, ep Episode, result *Completion) error {
	p, err := c.readProgress(ctx, t, true)
	if err != nil {
		return err
	}
	if ep.Season > 0 && !p.Episodes[[2]int{ep.Season, ep.Number}] {
		return errors.New("Trakt: aired progress does not yet confirm the played episode")
	}
	if p.Completed < p.Aired {
		result.Next, err = c.nextUnwatched(ctx, t, ep, p)
		return err
	}
	if p.Aired == 0 {
		return nil // A special is not evidence of even one regular episode.
	}
	var summary struct {
		IDs    traktIDs
		Aired  *int `json:"aired_episodes"`
		Status string
	}
	path := fmt.Sprintf("/shows/%d?extended=full", t.ID)
	if err := c.do(ctx, http.MethodGet, path, nil, &summary, false); err != nil {
		return err
	}
	if summary.IDs.Trakt != t.ID || summary.Aired == nil || *summary.Aired != p.Aired {
		return errors.New("Trakt: series summary does not confirm the aired episode count")
	}
	result.CaughtUp = true
	switch summary.Status {
	case "ended":
	case "canceled", "returning series", "continuing", "in production", "planned", "pilot", "upcoming", "post production", "released", "rumored":
		return nil // Don't infer that a season finale or a cancellation is the end.
	default:
		return errors.New("Trakt: unknown series status; completion not confirmed")
	}
	if p.pendingRegular {
		return errors.New("Trakt: progress still reports a next episode for this ended series")
	}
	all, err := c.episodes(ctx, t, true)
	if err != nil {
		return err
	}
	if len(all) != p.Aired {
		return errors.New("Trakt: regular episode inventory differs from watched progress")
	}
	for _, e := range all {
		if !p.Episodes[[2]int{e.Season, e.Number}] || (e.ID == ep.ID) != (e.Season == ep.Season && e.Number == ep.Number) {
			return errors.New("Trakt: regular episode identities differ from watched progress")
		}
	}
	result.SeriesComplete = true
	return nil
}

// Prefer Trakt's next_episode only if it's explicitly present and unwatched in
// the aired regular progress. When out-of-order plays leave an earlier gap and
// Trakt suggests nothing (or suggests a future episode), resolve that gap's ID.
func (c *Client) nextUnwatched(ctx context.Context, t Title, ep Episode, p ShowProgress) (*Episode, error) {
	if p.Next != nil && p.Next.ID != ep.ID {
		return p.Next, nil
	}
	var first [2]int
	for k, watched := range p.Episodes {
		if !watched && (first[0] == 0 || k[0] < first[0] || k[0] == first[0] && k[1] < first[1]) {
			first = k
		}
	}
	e, err := c.resolveEpisode(ctx, t.ID, first[0], first[1])
	if err != nil {
		return nil, err
	}
	next := p.unwatchedEpisode(&e)
	if next == nil || next.ID == ep.ID {
		return nil, errors.New("Trakt: could not confirm an unwatched aired episode")
	}
	return next, nil
}

// The public sync contract has a targeted idempotent removal, not a watchlist
// membership GET by media ID. Avoid reading the entire account before each
// completion: deleted:0 for this exact request is a no-op if already absent.
// https://github.com/trakt/trakt-api/blob/master/projects/api/src/contracts/sync/index.ts
func (c *Client) removeListed(ctx context.Context, item target) (bool, error) {
	var result struct {
		Deleted  map[string]*int
		NotFound map[string][]json.RawMessage `json:"not_found"`
	}
	if err := c.do(ctx, http.MethodPost, "/sync/watchlist/remove", item.body(), &result, true); err != nil {
		return false, err
	}
	invalid := errors.New("Trakt: watchlist removal was not confirmed")
	count := result.Deleted[item.group]
	if count == nil || (*count != 1 && *count != 0) {
		return false, invalid
	}
	for group, n := range result.Deleted {
		if n == nil || group != item.group && *n != 0 {
			return false, invalid
		}
	}
	for group, missing := range result.NotFound {
		if len(missing) == 0 {
			continue
		}
		// Some removals echo the missing item instead of just deleted:0.
		// Never interpret an unrelated/unidentified miss as our item's state.
		var m struct{ IDs traktIDs }
		if *count != 0 || group != item.group || len(missing) != 1 || json.Unmarshal(missing[0], &m) != nil || m.IDs.Trakt != item.id {
			return false, invalid
		}
	}
	return *count == 1, nil
}

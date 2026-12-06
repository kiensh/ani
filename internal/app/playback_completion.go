package app

import (
	"context"
	"fmt"
	"time"

	"ani/internal/player"
	"ani/internal/trakt"
	"ani/internal/tui"
)

type completionAccount interface {
	Connected() bool
	CompletePlayback(context.Context, trakt.Title, *trakt.Episode) (trakt.Completion, error)
}

func incompleteNotice(w player.WatchResult) string {
	if !w.Known {
		return "Watch time unavailable; not marked watched."
	}
	return fmt.Sprintf("Played %d%% of the timeline (90%% required); not marked watched.", int(w.Fraction*100))
}

// Keep the account untouched on every unmeasured or failed exit. Take the
// membership snapshot before launch as well as after: signing in after a film
// has already started doesn't turn an untracked play into a history write.
func playAndTrackMovie(ctx context.Context, opt *Options, account completionAccount, t trakt.Title, ep *trakt.Episode, launch func(bool) (player.WatchResult, error)) (tui.MoviePlaybackResult, error) {
	var r tui.MoviePlaybackResult
	identified := t.ID > 0 && ((t.Kind == "movie" && ep == nil) || (t.Kind == "series" && ep != nil && ep.ID > 0 && ep.Season >= 0 && ep.Number > 0))
	eligible := !opt.DryRun && opt.AutoTrack && identified && account.Connected()
	watch, err := launch(eligible)
	if err != nil || opt.DryRun {
		return r, err
	}
	switch {
	case !opt.AutoTrack:
		r.Notice = "Automatic tracking is off. Use m to mark watched."
	case !identified:
		r.Notice = "Could not identify the exact Trakt movie or episode; history unchanged."
	case !eligible || !account.Connected():
		r.Notice = "Played without Trakt tracking; history unchanged."
	case !watch.Completed():
		r.Notice = incompleteNotice(watch) + " Use m to mark manually."
	default:
		// This timeout starts after playback, not before the player opens.
		syncCtx, stop := context.WithTimeout(ctx, 45*time.Second)
		defer stop()
		completion, syncErr := account.CompletePlayback(syncCtx, t, ep)
		r = tui.TraktPlaybackResult(t, ep, completion)
		if syncErr != nil {
			return r, fmt.Errorf("Trakt sync: %w", syncErr)
		}
		if !r.HistoryConfirmed {
			return r, fmt.Errorf("Trakt did not confirm watch history")
		}
	}
	return r, nil
}

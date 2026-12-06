package app

import (
	"fmt"

	"ani/internal/mal"
	"ani/internal/playable"
	"ani/internal/tui"
)

// MAL stores one contiguous watched count, not a set of independently watched
// episodes. A skipped episode, season pack or unidentified file cannot advance it.
func animeEpisode(item *mal.Item, pick *playable.Release) int {
	if item == nil || item.MalID <= 0 || pick == nil || pick.IsBatch || (!pick.IsStream() && pick.FileCount != 1) {
		return 0
	}
	ep := pick.Episode
	if ep == 0 && item.TotalEps == 1 {
		ep = 1
	} // one-episode movies/specials don't always carry an episode number
	if ep <= 0 || (item.TotalEps > 0 && ep > item.TotalEps) {
		return 0
	}
	return ep
}

type malCompletionOps struct {
	read    func(int, bool) (mal.Item, error)
	write   func(int, int, string, bool, bool) error
	confirm func(string) bool
}

// Called only after a qualifying mpv exit position. Re-read account progress after the
// player exits, not before a feature-length film. Never regress the count or
// automatically claim that unwatched intervening episodes were seen.
func finishAnime(item *mal.Item, pick *playable.Release, debug bool, ops malCompletionOps) (string, error) {
	ep := animeEpisode(item, pick)
	if ep == 0 {
		return "Cannot identify one MAL episode; progress unchanged.", nil
	}
	fresh, err := ops.read(item.MalID, debug)
	if err != nil {
		return "", fmt.Errorf("could not verify MAL progress; no update sent: %w", err)
	}
	if fresh.MalID != item.MalID || fresh.WatchedEps < 0 {
		return "", fmt.Errorf("could not verify the MAL entry; no update sent")
	}
	// Preserve the session's AniDB mapping and other provider-only fields.
	item.WatchedEps, item.ListStatus, item.TotalEps = fresh.WatchedEps, fresh.ListStatus, fresh.TotalEps
	if animeEpisode(&fresh, pick) != ep {
		return "Episode could not be verified against MAL; progress unchanged.", nil
	}
	if ep <= fresh.WatchedEps || fresh.ListStatus == "completed" {
		return "Already watched on MAL; progress unchanged.", nil
	}
	if ep != fresh.WatchedEps+1 {
		return fmt.Sprintf("MAL is at episode %d; skipped automatic update to %d. Use Set Episode to change it manually.", fresh.WatchedEps, ep), nil
	}
	status := fresh.ListStatus
	if status == "" || status == "plan_to_watch" {
		status = "watching"
	}
	if fresh.TotalEps > 0 && ep == fresh.TotalEps && ops.confirm(fresh.Title) {
		status = "completed"
	}
	if err := ops.write(item.MalID, ep, status, false, debug); err != nil {
		return "", fmt.Errorf("MAL progress update not confirmed: %w", err)
	}
	item.WatchedEps, item.ListStatus = ep, status
	return fmt.Sprintf("MAL: episode %d watched · %s", ep, mal.TitleCase(status)), nil
}

func promptCompleted(title string) bool { ok, _ := tui.RunCompletedPrompt(title); return ok }

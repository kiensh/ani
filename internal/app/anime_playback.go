package app

import (
	"fmt"

	"ani/internal/mal"
	"ani/internal/playable"
	"ani/internal/player"
)

type animePlaybackOps struct {
	linked   func() bool
	play     func(p *playable.Release, track bool) (player.WatchResult, error)
	download func(string) error
	mal      malCompletionOps
}

func animePlayer(opt *Options) animePlaybackOps {
	return animePlaybackOps{
		linked:   mal.LoggedIn,
		download: func(magnet string) error { return player.RunDownload(magnet, opt.Dir, opt.DryRun) },
		mal:      malCompletionOps{mal.AnimeItem, mal.SetStatus, promptCompleted},
		play: func(p *playable.Release, track bool) (player.WatchResult, error) {
			if p.IsStream() {
				if track {
					return player.RunTrackedPlayURL(p.StreamURL, p.Title, p.Referer, p.SubtitleURL, opt.Player, false)
				}
				return player.WatchResult{}, player.RunPlayURL(p.StreamURL, p.Title, p.Referer, p.SubtitleURL, opt.Player, opt.DryRun)
			}
			if track {
				return player.RunTrackedPlay(p.Magnet, p.Title, opt.Player, false)
			}
			return player.WatchResult{}, player.RunPlay(p.Magnet, p.Title, opt.Player, opt.DryRun)
		},
	}
}

func playAnimeRelease(item *mal.Item, pick *playable.Release, action string, opt *Options, ops animePlaybackOps) (string, error) {
	if action == "download" {
		if pick.IsStream() {
			return "Download is not supported for streams.", nil
		}
		if err := ops.download(pick.Magnet); err != nil {
			return "", err
		}
		return "Downloaded; MAL progress unchanged.", nil
	}
	if action != "play" {
		return "", fmt.Errorf("unknown release action %q", action)
	}
	track := opt.AutoTrack && !opt.DryRun && animeEpisode(item, pick) > 0 && ops.linked()
	watch, err := ops.play(pick, track)
	if err != nil || opt.DryRun {
		return "", err
	}
	if !track {
		if item != nil && item.MalID > 0 {
			return "Played without automatic MAL tracking. Use Set Episode to update manually.", nil
		}
		return "", nil
	}
	if !watch.Completed() {
		return incompleteNotice(watch), nil
	}
	if !ops.linked() {
		return "No connected MAL account; progress unchanged.", nil
	}
	notice, err := finishAnime(item, pick, opt.Debug, ops.mal)
	if err != nil {
		// A sync error is not a playback error. Surface it when we return to
		// the picker instead of exiting or trying a second ambiguous write.
		return err.Error(), nil
	}
	return notice, nil
}

package app

import (
	"errors"
	"strings"
	"testing"

	"ani/internal/mal"
	"ani/internal/playable"
	"ani/internal/player"
)

func TestAnimePlaybackWriteGate(t *testing.T) {
	one := playable.Release{Episode: 2, Magnet: "fixture", FileCount: 1}
	stream := playable.Release{Episode: 2, StreamURL: "fixture"}
	for _, tc := range []struct {
		name, action                   string
		pick                           playable.Release
		dry, disabled, signedOut, fail bool
		wantMeasure, wantWrite         bool
	}{
		{name: "single-file torrent", action: "play", pick: one, wantMeasure: true, wantWrite: true},
		{name: "stream episode", action: "play", pick: stream, wantMeasure: true, wantWrite: true},
		{name: "download", action: "download", pick: one},
		{name: "stream download", action: "download", pick: stream},
		{name: "dry run", action: "play", pick: one, dry: true},
		{name: "tracking off", action: "play", pick: one, disabled: true},
		{name: "signed out", action: "play", pick: one, signedOut: true},
		{name: "unknown file count", action: "play", pick: playable.Release{Episode: 2}},
		{name: "multiple files", action: "play", pick: playable.Release{Episode: 2, FileCount: 3}},
		{name: "batch", action: "play", pick: playable.Release{Episode: 2, FileCount: 1, IsBatch: true}},
		{name: "ambiguous episode", action: "play", pick: playable.Release{FileCount: 1}},
		{name: "player failed", action: "play", pick: one, fail: true, wantMeasure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := mal.Item{MalID: 15, TotalEps: 12, WatchedEps: 1, ListStatus: "watching"}
			var plays, downloads, reads, writes int
			ops := animePlaybackOps{
				linked:   func() bool { return !tc.signedOut },
				download: func(string) error { downloads++; return nil },
				play: func(_ *playable.Release, measure bool) (player.WatchResult, error) {
					plays++
					if measure != tc.wantMeasure {
						t.Fatalf("measure=%v", measure)
					}
					w := player.WatchResult{Known: true, Fraction: .90}
					if tc.fail {
						return w, errors.New("decode failed")
					}
					return w, nil
				},
				mal: malCompletionOps{read: func(int, bool) (mal.Item, error) { reads++; return item, nil }, write: func(id, ep int, status string, dry, debug bool) error {
					writes++
					if id != 15 || ep != 2 || status != "watching" || dry {
						t.Fatalf("wrong MAL write: %d, %d, %s, %v", id, ep, status, dry)
					}
					return nil
				}},
			}
			_, err := playAnimeRelease(&item, &tc.pick, tc.action, &Options{AutoTrack: !tc.disabled, DryRun: tc.dry}, ops)
			if (err != nil) != tc.fail || (plays == 1) != (tc.action == "play") || (downloads == 1) != (tc.action == "download" && !tc.pick.IsStream()) || reads != writes || writes > 1 || (writes == 1) != tc.wantWrite {
				t.Fatalf("plays=%d downloads=%d reads=%d writes=%d err=%v", plays, downloads, reads, writes, err)
			}
		})
	}
}

func TestAnimeIncompleteNeverReadsOrWritesMAL(t *testing.T) {
	item := mal.Item{MalID: 3, TotalEps: 12}
	r := playable.Release{StreamURL: "fixture", Episode: 1}
	for _, w := range []player.WatchResult{{Known: true, Fraction: .8999}, {Fraction: 1}} {
		ops := animePlaybackOps{linked: func() bool { return true }, play: func(*playable.Release, bool) (player.WatchResult, error) { return w, nil }}
		notice, err := playAnimeRelease(&item, &r, "play", &Options{AutoTrack: true}, ops) // missing MAL ops must not be called
		if err != nil || !strings.Contains(notice, "not marked watched") || item.WatchedEps != 0 {
			t.Fatalf("notice=%q item=%+v err=%v", notice, item, err)
		}
	}
}

func TestAnimeCompletionUsesFreshProgressAndConfirmsSeries(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		ep, total, current           int
		status                       string
		consent, failRead, failWrite bool
		wantConfirm                  bool
		wantStatus                   string // empty means no write
	}{
		{name: "single unnumbered movie", total: 1, consent: true, wantConfirm: true, wantStatus: "completed"},
		{name: "decline completed status", ep: 3, total: 3, current: 2, status: "watching", wantConfirm: true, wantStatus: "watching"},
		{name: "plan to watch", ep: 1, total: 12, status: "plan_to_watch", wantStatus: "watching"},
		{name: "remote already advanced", ep: 2, total: 12, current: 4, status: "watching"},
		{name: "gap in remote progress", ep: 4, total: 12, current: 2, status: "watching"},
		{name: "already completed", ep: 2, total: 12, current: 1, status: "completed"},
		{name: "read failed", ep: 1, total: 12, failRead: true},
		{name: "write failed", ep: 2, total: 12, current: 1, status: "watching", failWrite: true, wantStatus: "watching"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := mal.Item{MalID: 12, AnidbAID: 99, TotalEps: tc.total}
			fresh := mal.Item{MalID: 12, TotalEps: tc.total, WatchedEps: tc.current, ListStatus: tc.status}
			ep := tc.ep
			if ep == 0 {
				ep = 1
			}
			writes, confirms := 0, 0
			ops := malCompletionOps{
				read: func(id int, _ bool) (mal.Item, error) {
					if id != item.MalID {
						t.Fatal(id)
					}
					if tc.failRead {
						return mal.Item{}, errors.New("offline")
					}
					return fresh, nil
				},
				confirm: func(string) bool { confirms++; return tc.consent },
				write: func(id, n int, status string, dry, debug bool) error {
					writes++
					if id != item.MalID || n != ep || status != tc.wantStatus || dry {
						t.Fatalf("unexpected MAL write: %d %d %s", id, n, status)
					}
					if tc.failWrite {
						return errors.New("lost acknowledgment")
					}
					return nil
				},
			}
			_, err := finishAnime(&item, &playable.Release{Episode: tc.ep, FileCount: 1}, false, ops)
			if (err != nil) != (tc.failRead || tc.failWrite) || (confirms == 1) != tc.wantConfirm || (writes == 1) != (tc.wantStatus != "") || item.AnidbAID != 99 {
				t.Fatalf("writes=%d confirms=%d item=%+v err=%v", writes, confirms, item, err)
			}
			want := tc.current
			if writes == 1 && !tc.failWrite {
				want = ep
			}
			if item.WatchedEps != want {
				t.Errorf("local progress=%d, want %d", item.WatchedEps, want)
			}
		})
	}
}

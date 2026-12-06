package trakt

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestWatchedProgressUsesOneAuthenticatedReadForSeriesAndEpisodes(t *testing.T) {
	const path = "/shows/35/progress/watched?hidden=true&specials=true&count_specials=false"
	const body = `{"aired":8,"completed":1,"seasons":[
		{"number":0,"episodes":[{"number":1,"completed":true}]},
		{"number":1,"episodes":[{"number":1,"completed":false},{"number":2,"completed":true}]}]}`
	c := libraryClient(t, libGet(path, body))
	p, err := c.WatchedProgress(t.Context(), Title{Kind: "series", ID: 35})
	if err != nil || p.Completed != 1 || p.Aired != 8 || len(p.Episodes) != 3 {
		t.Fatalf("progress = %+v, %v", p, err)
	}
	if !p.Episodes[[2]int{0, 1}] || !p.Episodes[[2]int{1, 2}] {
		t.Fatal("lost the special or completed episode")
	}
	if seen, listed := p.Episodes[[2]int{1, 1}]; seen || !listed {
		t.Fatal("explicitly unplayed episode not distinguished from a missing one")
	}
	if _, ok := p.Episodes[[2]int{1, 3}]; ok {
		t.Fatal("implied that an omitted episode was unwatched")
	}
}

func TestPreviewNextRequiresAnExplicitUnwatchedAiredRegularEpisode(t *testing.T) {
	const path = "/shows/35/progress/watched?hidden=true&specials=true&count_specials=false"
	const prefix = `{"aired":2,"completed":1,"seasons":[{"number":1,"episodes":[{"number":1,"completed":false},{"number":2,"completed":true}]}],"next_episode":`
	for _, tc := range []struct {
		next string
		ok   bool
	}{
		{`{"season":1,"number":1,"ids":{"trakt":345}}`, true},
		{`{"season":0,"number":1,"ids":{"trakt":345}}`, false},
		{`{"season":1,"number":1,"first_aired":"2099-01-01T12:00:00Z","ids":{"trakt":345}}`, false},
		{`{"season":1,"number":2,"ids":{"trakt":345}}`, false},
		{`{"season":1,"number":3,"ids":{"trakt":345}}`, false},
		{`{"season":1,"number":1}`, false},
		{`null`, false},
	} {
		p, err := libraryClient(t, libGet(path, prefix+tc.next+"}")).WatchedProgress(t.Context(), Title{Kind: "series", ID: 35})
		if err != nil || (p.Next != nil) != tc.ok || tc.ok && *p.Next != (Episode{Season: 1, Number: 1, ID: 345}) {
			t.Errorf("next %s: %+v (%v)", tc.next, p.Next, err)
		}
	}
}

func TestPreviewCannotUseAnIncompletePrivateListAsNegativeEvidence(t *testing.T) {
	item := libGet("/users/me/watchlist/movie,show/rank?extended=full&limit=100&page=1", `[]`)
	item.page, item.pageCount, item.itemCount = "1", "1", "3"
	c := libraryClient(t, item)
	if _, err := c.Watchlist(t.Context()); err == nil {
		t.Fatal("an empty final page cannot contradict the total number of entries")
	}
	first := libGet("/users/me/watchlist/movie,show/rank?extended=full&limit=100&page=1", `[{"type":"movie","movie":{"title":"A","ids":{"trakt":7}}}]`)
	first.pageCount = "2"
	c = libraryClient(t, first, libGet("/users/me/watchlist/movie,show/rank?extended=full&limit=100&page=2", `[]`))
	if _, err := c.Watchlist(t.Context()); err == nil {
		t.Fatal("an absent advertised page must not become negative membership evidence")
	}
	history := libGet(checkMovie, `[]`)
	history.page, history.pageCount, history.itemCount = "1", "2", "2"
	c = libraryClient(t, history)
	if _, err := c.IsWatched(t.Context(), Title{Kind: "movie", ID: 12}, 0, 0); err == nil {
		t.Fatal("reported a movie as not watched on a truncated history response")
	}
}

func TestWatchedProgressRejectsInconclusiveReads(t *testing.T) {
	const path = "/shows/35/progress/watched?hidden=true&specials=true&count_specials=false"
	for _, body := range []string{
		`null`, `{}`, `{"completed":0,"seasons":[]}`, `{"aired":1,"completed":0}`,
		`{"aired":1,"completed":0,"seasons":[{"episodes":[]}]}`,
		`{"aired":1,"completed":0,"seasons":[{"number":0}]}`,
		`{"aired":1,"completed":0,"seasons":[{"number":1,"episodes":[{"number":1}]}]}`,
		`{"aired":1,"completed":0,"seasons":[{"number":1,"episodes":[{"number":1,"completed":true},{"number":1,"completed":false}]}]}`,
	} {
		c := libraryClient(t, libGet(path, body))
		if _, err := c.WatchedProgress(t.Context(), Title{Kind: "series", ID: 35}); err == nil {
			t.Errorf("accepted incomplete or inconsistent progress: %s", body)
		}
	}
	c := libraryClient(t)
	for _, item := range []Title{{Kind: "series"}, {Kind: "movie", ID: 35}} {
		if _, err := c.WatchedProgress(t.Context(), item); err == nil {
			t.Errorf("queried a non-series target: %+v", item)
		}
	}
}

const (
	movieBody     = `{"movies":[{"ids":{"trakt":12}}]}`
	seriesBody    = `{"shows":[{"ids":{"trakt":17}}]}`
	episodeBody   = `{"episodes":[{"ids":{"trakt":71}}]}`
	progressPath  = "/shows/17/progress/watched?hidden=true"
	summaryPath   = "/shows/17?extended=full"
	inventoryPath = "/shows/17/seasons?extended=episodes,full"
	removePath    = "/sync/watchlist/remove"
	playedEpisode = `[{"type":"episode","episode":{"season":1,"number":3,"ids":{"trakt":71}},"show":{"ids":{"trakt":17}}}]`
	allWatched    = `{"aired":3,"completed":3,"seasons":[{"number":0},{"number":1,"aired":3,"completed":3,"episodes":[{"number":1,"completed":true},{"number":2,"completed":true},{"number":3,"completed":true}]}]}`
	endedSummary  = `{"ids":{"trakt":17},"aired_episodes":3,"status":"ended"}`
	inventory     = `[{"number":0},{"number":1,"episode_count":3,"aired_episodes":3,"episodes":[{"season":1,"number":1,"ids":{"trakt":50}},{"season":1,"number":2,"ids":{"trakt":3}},{"season":1,"number":3,"ids":{"trakt":71}}]}]`
)

func TestCompleteMovieReconcilesOnlyExactItem(t *testing.T) {
	movie := Title{Kind: "movie", ID: 12}
	for _, tc := range []struct {
		name, ack    string
		old, removed bool
	}{
		{"old play: no duplicate, listed", `{"deleted":{"movies":1}}`, true, true},
		{"first play: automatically removed", `{"deleted":{"movies":0},"not_found":{"movies":[]}}`, false, false},
		{"exact item already absent", `{"deleted":{"movies":0},"not_found":{"movies":[{"ids":{"trakt":12}}]}}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []libCall
			if !tc.old {
				calls = append(calls, libGet(checkMovie, `[]`), libPost("/sync/history", movieBody, `{"added":{"movies":1}}`))
			}
			calls = append(calls, libGet(checkMovie, moviePlayed), libPost(removePath, movieBody, tc.ack))
			got, err := libraryClient(t, calls...).CompletePlayback(t.Context(), movie, nil)
			if err != nil || got != (Completion{HistoryConfirmed: true, Removed: tc.removed}) {
				t.Fatalf("completion = %+v, %v", got, err)
			}
		})
	}
}

func TestCompleteMovieStopsAfterInconclusiveHistoryOrCleanup(t *testing.T) {
	movie := Title{Kind: "movie", ID: 12}
	add := libPost("/sync/history", movieBody, `{"added":{"movies":1}}`)
	for _, tc := range []struct {
		name                 string
		calls                []libCall
		confirmed, uncertain bool
	}{
		{"precheck unknown", []libCall{libGet(checkMovie, `null`)}, false, false},
		{"append rejected", []libCall{libGet(checkMovie, `[]`), {method: "POST", path: "/sync/history", body: movieBody, status: 403}}, false, false},
		{"append server failure", []libCall{libGet(checkMovie, `[]`), {method: "POST", path: "/sync/history", body: movieBody, status: 500}}, false, true},
		{"partial append", []libCall{libGet(checkMovie, `[]`), libPost("/sync/history", movieBody, `{"added":{"episodes":1}}`)}, false, true},
		{"contradictory counts", []libCall{libGet(checkMovie, `[]`), libPost("/sync/history", movieBody, `{"added":{"movies":1,"episodes":1}}`)}, false, true},
		{"unconfirmed readback", []libCall{libGet(checkMovie, `[]`), add, libGet(checkMovie, `[]`)}, false, true},
		{"wrong item on readback", []libCall{libGet(checkMovie, `[]`), add, libGet(checkMovie, `[{"type":"movie","movie":{"ids":{"trakt":99}}}]`)}, false, true},
		{"partial remove", []libCall{libGet(checkMovie, moviePlayed), libPost(removePath, movieBody, `{"deleted":{}}`)}, true, true},
		{"missing and deleted", []libCall{libGet(checkMovie, moviePlayed), libPost(removePath, movieBody, `{"deleted":{"movies":1},"not_found":{"movies":[{"ids":{"trakt":12}}]}}`)}, true, true},
		{"unrelated miss", []libCall{libGet(checkMovie, moviePlayed), libPost(removePath, movieBody, `{"deleted":{"movies":0},"not_found":{"movies":[{}]}}`)}, true, true},
		{"remove counts null", []libCall{libGet(checkMovie, moviePlayed), libPost(removePath, movieBody, `{"deleted":{"movies":null}}`)}, true, true},
		{"remove server failure", []libCall{libGet(checkMovie, moviePlayed), {method: "POST", path: removePath, body: movieBody, status: 503}}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := libraryClient(t, tc.calls...).CompletePlayback(t.Context(), movie, nil)
			if err == nil || got != (Completion{HistoryConfirmed: tc.confirmed, WriteUncertain: tc.uncertain}) {
				t.Fatalf("completion = %+v, %v", got, err)
			}
		})
	}
}

func TestSeriesCompletionPicksAnUnwatchedAiredEpisode(t *testing.T) {
	const gap = `{"season":1,"number":2,"title":"The gap","ids":{"trakt":3}}`
	const progress = `{"aired":3,"completed":2,"next_episode":%s,"seasons":[{"number":1,"aired":3,"completed":2,"episodes":[{"number":1,"completed":true},{"number":2,"completed":false},{"number":3,"completed":true}]}]}`
	show := Title{Kind: "series", ID: 17}
	ep := Episode{Season: 1, Number: 3, ID: 71}
	for _, tc := range []struct {
		name, next string
		fallback   bool
	}{
		{"use authenticated suggestion", gap, false},
		{"gap before last watched", `null`, true},
		{"suggested future episode not in aired progress", `{"season":2,"number":1,"ids":{"trakt":99}}`, true},
		{"ignore special", `{"season":0,"number":2,"ids":{"trakt":90}}`, true},
		{"ignore already watched", `{"season":1,"number":1,"ids":{"trakt":50}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := []libCall{libGet(checkEp, `[]`), libPost("/sync/history", episodeBody, `{"added":{"episodes":1}}`), libGet(checkEp, playedEpisode), libGet(progressPath, fmt.Sprintf(progress, tc.next))}
			if tc.fallback {
				calls = append(calls, libGet("/shows/17/seasons/1/episodes/2", gap))
			}
			got, err := libraryClient(t, calls...).CompletePlayback(t.Context(), show, &ep)
			want := Completion{HistoryConfirmed: true, Next: &Episode{Season: 1, Number: 2, ID: 3, Name: "The gap"}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("completion = %+v (next %+v), %v", got, got.Next, err)
			}
		})
	}
}

func TestSeriesCompletionRequiresVerifiedEndAndAllRegularEpisodes(t *testing.T) {
	show := Title{Kind: "series", ID: 17}
	ep := Episode{Season: 1, Number: 3, ID: 71}
	for _, tc := range []struct {
		name, progress, summary, catalog, removal string
		caught, complete, removed, wantErr        bool
	}{
		{"ended missing optional specials", allWatched, endedSummary, inventory, `{"deleted":{"shows":1}}`, true, true, true, false},
		{"ended already off watchlist", allWatched, endedSummary, inventory, `{"deleted":{"shows":0}}`, true, true, false, false},
		{"ongoing caught up, never remove or re-add", allWatched, strings.Replace(endedSummary, "ended", "returning series", 1), "", "", true, false, false, false},
		{"unknown status", allWatched, strings.Replace(endedSummary, "ended", "unknown", 1), "", "", true, false, false, true},
		{"ongoing with upcoming next", strings.Replace(allWatched, `"seasons":`, `"next_episode":{"season":2,"number":1,"ids":{"trakt":99}},"seasons":`, 1), strings.Replace(endedSummary, "ended", "returning series", 1), "", "", true, false, false, false},
		{"ended conflicts with an upcoming episode", strings.Replace(allWatched, `"seasons":`, `"next_episode":{"season":2,"number":1,"ids":{"trakt":99}},"seasons":`, 1), endedSummary, "", "", true, false, false, true},
		{"don't confuse old plays with current rewatch", strings.Replace(allWatched, `"seasons":`, `"reset_at":"2025-01-01T00:00:00Z","seasons":`, 1), "", "", "", false, false, false, true},
		{"summary missing counts", allWatched, `{"ids":{"trakt":17},"status":"ended"}`, "", "", false, false, false, true},
		{"summary for different show", allWatched, strings.Replace(endedSummary, "17", "8", 1), "", "", false, false, false, true},
		{"regular episode omitted from progress", strings.Replace(allWatched, `{"number":1,"completed":true},`, "", 1), "", "", "", false, false, false, true},
		{"mislabeled progress episodes", strings.Replace(allWatched, `"number":1,"completed":true`, `"number":8,"completed":true`, 1), endedSummary, inventory, "", true, false, false, true},
		{"missing progress count", strings.Replace(allWatched, `"completed":3,`, "", 1), "", "", "", false, false, false, true},
		{"history not yet in progress", strings.ReplaceAll(allWatched, `"number":3,"completed":true`, `"number":4,"completed":true`), "", "", "", false, false, false, true},
		{"regular catalog contains unaired", allWatched, endedSummary, strings.Replace(inventory, `"episode_count":3`, `"episode_count":4`, 1), "", true, false, false, true},
		{"wrong catalog episode ID", allWatched, endedSummary, strings.Replace(inventory, `"trakt":71`, `"trakt":72`, 1), "", true, false, false, true},
		{"catalog air date conflicts with watched status", allWatched, endedSummary, strings.Replace(inventory, `"number":3,"ids"`, `"number":3,"first_aired":"2099-01-01T01:00:00Z","ids"`, 1), "", true, false, false, true},
		{"missing season count", allWatched, endedSummary, strings.Replace(inventory, `"episode_count":3,`, "", 1), "", true, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := []libCall{libGet(checkEp, playedEpisode), libGet(progressPath, tc.progress)}
			if tc.summary != "" {
				calls = append(calls, libGet(summaryPath, tc.summary))
			}
			if tc.catalog != "" {
				calls = append(calls, libGet(inventoryPath, tc.catalog))
			}
			if tc.removal != "" {
				calls = append(calls, libPost(removePath, seriesBody, tc.removal))
			}
			got, err := libraryClient(t, calls...).CompletePlayback(t.Context(), show, &ep)
			want := Completion{HistoryConfirmed: true, CaughtUp: tc.caught, SeriesComplete: tc.complete, Removed: tc.removed}
			if (err != nil) != tc.wantErr || got != want {
				t.Fatalf("completion = %+v, %v; want %+v (error %t)", got, err, want, tc.wantErr)
			}
		})
	}
}

func TestCompletePlaybackRejectsAmbiguousOrMismatchedTargets(t *testing.T) {
	movie, show := Title{Kind: "movie", ID: 12}, Title{Kind: "series", ID: 17}
	c := libraryClient(t)
	for _, tc := range []struct {
		t  Title
		ep *Episode
	}{{Title{}, nil}, {show, nil}, {movie, &Episode{Season: 1, Number: 3, ID: 71}}, {show, &Episode{Season: -1, Number: 3, ID: 71}}, {show, &Episode{ID: 71}}, {show, &Episode{Season: 1, Number: 3}}} {
		if got, err := c.CompletePlayback(t.Context(), tc.t, tc.ep); err == nil || got != (Completion{}) {
			t.Fatalf("accepted %+v, %+v", tc.t, tc.ep)
		}
	}
	for _, played := range []string{strings.Replace(playedEpisode, "17", "18", 1), strings.Replace(playedEpisode, `"season":1`, `"season":2`, 1), strings.Replace(playedEpisode, `"number":3`, `"number":1`, 1)} {
		c := libraryClient(t, libGet(checkEp, played))
		if got, err := c.CompletePlayback(t.Context(), show, &Episode{Season: 1, Number: 3, ID: 71}); err == nil || got != (Completion{}) {
			t.Fatalf("accepted mismatched history: %+v", got)
		}
	}
}

func TestInProgressUsesAccountUpNextUntilAnEmptyPage(t *testing.T) {
	const prefix = "/sync/progress/up_next?extended=full&limit=100&page="
	const first = `[{"show":{"title":"One","ids":{"trakt":12}},"progress":{"next_episode":null}}]`
	one, two := libGet(prefix+"1", first), libGet(prefix+"2", `[{"show":{"title":"Two","ids":{"trakt":97}}}]`)
	one.pageCount, one.itemCount, two.pageCount, two.itemCount = "1", "1", "1", "1" // placeholders
	got, err := libraryClient(t, one, two, libGet(prefix+"3", `[]`)).InProgress(t.Context())
	want := []Title{{Kind: "series", Name: "One", ID: 12}, {Kind: "series", Name: "Two", ID: 97}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("InProgress = %+v, %v", got, err)
	}
	for _, bad := range []libCall{libGet(prefix+"2", `null`), libGet(prefix+"2", first), libGet(prefix+"2", `[{"show":null}]`), {method: "GET", path: prefix + "2", status: 503}} {
		if got, err := libraryClient(t, one, bad).InProgress(t.Context()); err == nil || got != nil {
			t.Fatalf("returned partial shelf: %+v, %v", got, err)
		}
	}
}

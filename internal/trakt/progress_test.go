package trakt

import "testing"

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

package tui

// MediaSource selects what to browse, not which service supplies playback.
// The empty value returned by a screen means quit rather than switch.
type MediaSource string

const (
	MediaAnime  MediaSource = "anime"
	MediaMovies MediaSource = "movies"
)

// Use identical entries on both sides of Tab, including the signed-out landing.
func mediaSourceCommands(active MediaSource) []Command {
	return []Command{
		{Category: "Source", Title: choiceLabel("Anime", MediaAnime == active), Intent: "source:anime", Keywords: "anime MAL MyAnimeList"},
		{Category: "Source", Title: choiceLabel("Movies & TV", MediaMovies == active), Intent: "source:movies", Keywords: "films series Trakt watchlist history"},
	}
}

# Movie and TV tracking with Trakt

The binary is still `ani`; **Watchpane** is the Trakt app registration. Tracking is optional and does not affect anime or MyAnimeList.

## Connect your own account

1. Set `TRAKT_CLIENT_ID` in your environment, in `.env` in the directory where you run `ani`, or in `ani/.env` under the OS user config directory. For this checkout the existing ignored `.env` works. Do not put a client secret, password, or user token in it. Development app registrations only allow the owner and invited testers to sign in.
2. Start `ani` (from this checkout: `go run ./cmd/ani`). Press **Tab** to switch from **Anime** to **Movies & TV**, or select **Movies & TV** in the command palette (`:` → **Source**). On first entry while signed out, choose **Connect Trakt** or continue without an account. You can also use **L** or the **Account** section of the movie palette to connect later. Enter the code shown in the picker **on Trakt's website** and approve Watchpane. Keep the picker open; it detects approval and enables tracking in place. If the browser doesn't open, use the verification URL on screen. `ani trakt login` remains an optional CLI shortcut, not a requirement.
3. `ani trakt status` checks for locally saved authorization. `ani trakt watchlist` reads your movie/show watchlist; `ani trakt history` reads the 20 most recent movie/episode history entries. These two commands are read-only.

This uses device authorization, not a callback server. If you registered a different redirect URI from `http://127.0.0.1:8765/callback`, set `TRAKT_REDIRECT_URI` to the registered value for token refresh.

## Command mode

Anime, Movies & TV, and release providers use the same browser. **:** opens commands inside its left list pane; the source header, view badges and right-hand selection preview stay in place. **Ctrl+P** also opens it, including while you're typing in a title search or list filter where `:` is literal. Type to filter commands, use **↑/↓** to select, **Enter** to run, and **Esc** to return without changing the selection. **Source** and **View** always mean the same thing; actions and account commands depend on the selected item and service. The selected item's preview stays beside the commands on wide terminals; narrow windows stack it or show just the selected title when space is tight.

## Browse movies and shows

Movies & TV opens on **My Watchlist**, even if empty. **/** searches Trakt for movies and TV series; `ani --movies Breaking Bad` opens those search results directly. Use **v** to cycle **My Watchlist → Recent Releases → Watched Movies → In Progress**, or pick any shelf from **: → View**. **Watched Movies** lists the distinct films you have marked watched on Trakt, not just the last 20 plays. **In Progress** uses Trakt's Up Next list for shows you've started, independently of your watchlist. For dated movie and episode plays, `ani trakt history` shows recent activity. **Recent Releases** covers Trakt’s public release calendars for the last seven UTC dates: movie releases and new-series premieres, not new uploads at a playback provider. Search, releases, and episode lists require the app client ID but not a linked personal account; the personal shelves require sign-in.

When connected, the selection preview shows **Watched** and **My Watchlist** separately for a movie. For a series it shows watched vs. aired episode counts; on an episode it shows that episode’s watched status and the **series’** watchlist membership. A pending or unavailable account read is not treated as “no.” Browsing or opening commands never marks anything watched. Press **r** on a shelf to refresh.

The same Trakt record supplies the title, year, poster, overview, genres, runtime and rating on all shelves and in search. If a list row lacks artwork or details, the focused preview can retrieve its Trakt summary **by ID**, not by title. Watched Movies requests poster URLs alongside the watched list, so neighboring thumbnails can load before you highlight them. The picker gives the highlighted poster priority and preloads up to 12 visible posters, not the whole library. If artwork metadata puts a very large watched list over the response size limit, ani loads the compact list instead and looks up missing art on focus. Revisiting a warm title at the same size reuses its rendered thumbnail, including after switching sources. Downloads are also cached across launches under the OS user cache directory in `ani/trakt-posters`. Preloading does not start playback or look up other titles’ account status; a row without an artwork URL uses the normal focused lookup. WebP artwork uses Kitty graphics where available; the text-thumbnail fallback can decode WebP with `ffmpeg` on PATH.

Only choosing **Play** (or playing with a subtitle file) asks FlixHQ for a stream. If several provider pages could match, the picker may ask you to choose a **playback source**; that choice does not change the Trakt item.

## Subtitles in Movies & TV

**Enter** plays the selected movie or episode and attaches full English captions when the provider has them, even if the video has no embedded track. It prefers a regular English track, then English SDH/CC; a forced-only or commentary track is not a substitute for the dialogue. If the provider has none, the video still plays. **s** (or `:` → **Play with subtitle file…**) lets you paste a local `.srt`, `.vtt`, `.ass`, or `.ssa` path and press **Enter** to play with that file instead. From any shelf, select the Trakt movie or a particular episode first. The local file is used only for this playback; it is not uploaded, copied into your account, or deleted. Provider captions are downloaded into a private temporary file and removed when the player exits. In mpv, **j** cycles subtitle tracks and **v** toggles their visibility (default bindings). Use a subtitle file that matches the cut of the movie to keep dialogue in sync.

## Track a selection

In **Movies & TV**, search with **/**, enter a title and press **Enter**. Highlight a result and press **Space** for its **Actions**, or press **:** and search for `add` or `watched`. Choose **Add to My Watchlist** to save the movie for later, or **Mark movie as watched** to record it in your history. The direct shortcuts are **w** for watchlist and **m** for watched. For a series, add the series to your watchlist or select a specific episode before marking it watched. The picker already knows the chosen Trakt ID. Press **Enter** to confirm that exact item, or **Esc** to cancel. There is no second title search or match selection. A series watchlist entry refers to the series; a watched entry refers only to the selected season/episode, never an entire series. Manual marking works even if automatic tracking is off.

### When playback counts

By default, when you close mpv with a linked account, ani checks **where you left the movie or episode**. At **90% or later**, the terminal asks **“Mark as watched on Trakt?”** for the movie or specific episode you played. Press **Y** or **Enter** to confirm, or **N** or **Esc** to skip. Until you confirm, ani sends no history or watchlist update. If mpv resumes at the credits, you can close it immediately—even while paused. Seeking forward to 90% also triggers the prompt; closing below 90% does not. There is no minimum viewing time, and ani doesn't need a separate resume database.

On macOS, use **⌘W in the mpv video window** or **q** and leave the terminal open to answer the prompt. With `keep-open=yes`, the last frame stays on screen until you close the player. Downloads, dry runs, failed playback, and missing exit position or duration do not trigger the prompt. To turn off these Trakt prompts and automatic MAL progress updates, set `"auto_track": false` in `ani/config.json` in your OS user config directory.

- **Movie:** After confirming the movie in your Trakt history, ani removes it from My Watchlist if it is still there. A cleanup error does not undo confirmed history.
- **TV:** Only the selected episode is marked watched. The picker can highlight a verified next unwatched aired episode; it never autoplays. **Caught up** on an ongoing show is not **Series complete**. Ani explicitly removes a series only if Trakt confirms it has ended and every regular episode is watched. Trakt may change watchlist membership itself; ani does not add a show back. Use **In Progress** to find started shows.
- **Anime:** MAL advances only for the next consecutive, identified episode, not for a batch, a rewatch or a skipped episode. The final episode still prompts before setting the whole title's status to completed.

This records watch history, not a resume timestamp.

## Privacy and disconnecting

Your movie searches and catalog requests go to Trakt. Account reads and writes use your authorization; writes use the selected movie, show, or episode ID. FlixHQ is not contacted for browsing or tracking. Playback sends the selected title and, for TV, the requested episode to the playback provider. Stream URLs, page tokens and player referrers are not sent to Trakt. The global watchlist/history live in your Trakt account. The local artwork cache contains public images under hashed filenames; you can clear `ani/trakt-posters` in your OS cache directory without changing your account. Authorization tokens are stored in a private `trakt-token.json` in the OS user config directory under `ani` (on macOS: `~/Library/Application Support/ani/`), separate from MAL. Do not share this file.

Use **Account → Disconnect Trakt** in the Movies & TV palette, or `ani trakt logout`, to remove authorization from this device. Your online watchlist and history stay intact. To revoke access or remove online entries, use your Trakt account settings or lists.

Watchpane uses Trakt but is not endorsed or certified by Trakt. Developers and distributors must follow the [Trakt API use policy](https://developer.trakt.tv/docs/api-use-policy), including its restrictions on apps promoting copyright infringement. Registration is not approval of a playback source.

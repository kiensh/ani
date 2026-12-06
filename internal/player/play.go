package player

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func isMPV(player string) bool {
	base := filepath.Base(player)
	return base == "mpv" || (runtime.GOOS == "windows" && strings.EqualFold(base, "mpv.exe"))
}

// RunTrackedPlayURL plays a stream directly, preserving the provider's referrer
// and external subtitles. Custom players still run, but report an unknown exit position.
func RunTrackedPlayURL(streamURL, title, referer, subURL, player string, dryRun bool) (WatchResult, error) {
	return playURL(streamURL, title, referer, subURL, player, dryRun, true)
}

func playURL(streamURL, title, referer, subURL, player string, dryRun, tracked bool) (WatchResult, error) {
	if streamURL == "" {
		return WatchResult{}, errors.New("release has no stream URL")
	}
	if player == "" {
		player = "mpv"
	}
	if dryRun { // do not print signed URLs in debug logs
		streamURL = "<stream>"
		if referer != "" {
			referer = "<referrer>"
		}
		if subURL != "" {
			subURL = "<subtitles>"
		}
	}
	args := []string{"--force-media-title=" + title}
	if referer != "" {
		args = append(args, "--referrer="+referer)
	}
	if subURL != "" {
		args = append(args, "--sub-file="+subURL)
	}
	var s *watchSession
	if tracked && !dryRun && isMPV(player) {
		s, _ = newWatchSession(true) // a telemetry setup failure need not prevent direct playback
		if s != nil {
			defer s.close()
			args = append(args, "--script="+s.path("watch.lua"))
		}
	}
	cmd := exec.Command(player, append(args, "--", streamURL)...)
	if s != nil {
		cmd.Env = append(cmd.Environ(), "ANI_WATCH_DIR="+s.dir)
	}
	if err := RunWithSignals(cmd, dryRun); err != nil || s == nil {
		return WatchResult{}, err
	}
	return s.result()
}

// RunTrackedPlay streams a release via webtorrent. Only the caller knows whether
// the release denotes a particular episode (rather than a batch); the measurement
// is for the single actual media item mpv opened, never a release identity.
func RunTrackedPlay(magnet, title, player string, dryRun bool) (WatchResult, error) {
	return playTorrent(magnet, title, player, dryRun, true)
}

func playTorrent(magnet, title, player string, dryRun, tracked bool) (WatchResult, error) {
	if magnet == "" || strings.HasPrefix(magnet, "-") {
		return WatchResult{}, errors.New("invalid or missing magnet URI")
	}
	if player == "" {
		player = "mpv"
	}
	mode := player
	if isMPV(player) {
		mode = "mpv"
	}
	// Some webtorrent options run commands. Do not turn arbitrary player names into flags.
	switch mode {
	case "mpv", "vlc", "iina", "mplayer", "omx", "smplayer", "airplay", "chromecast", "dlna", "xbmc", "stdout":
	default:
		return WatchResult{}, errors.New("unsupported webtorrent player")
	}
	if dryRun {
		magnet = "<magnet>"
	}
	args := []string{"--not-on-top", "--" + mode}
	if mode != "mpv" || dryRun {
		return WatchResult{}, RunWithSignals(exec.Command("webtorrent", append(args, magnet)...), dryRun)
	}
	bin, err := exec.LookPath(player)
	if err != nil {
		return WatchResult{}, fmt.Errorf("find mpv: %w", err)
	}
	bin, err = filepath.Abs(bin)
	if err != nil {
		return WatchResult{}, err
	}
	s, err := newWatchSession(tracked)
	if err != nil {
		return WatchResult{}, fmt.Errorf("prepare torrent player: %w", err)
	}
	defer s.close()
	// webtorrent splits --player-args on spaces and may pass them through a
	// shell. Only a fixed literal crosses that boundary, even with a spaced
	// TMPDIR. User-controlled titles use mpv's byte-length quoting, never a
	// shell, Lua source or unquoted config value.
	if title != "" || tracked {
		if err := s.writeConfig(title, tracked); err != nil {
			return WatchResult{}, err
		}
		args = append(args, "--player-args=--include=player.conf")
	}
	if !filepath.IsAbs(magnet) && !strings.Contains(magnet, ":") {
		magnet, err = filepath.Abs(magnet) // preserve relative local .torrent inputs
		if err != nil {
			return WatchResult{}, err
		}
	}
	cmd := exec.Command("webtorrent", append(args, magnet)...)
	cmd.Dir = s.dir
	playerDir := filepath.Dir(bin)
	if runtime.GOOS != "windows" {
		// Some versions return success even when mpv fails before Lua starts.
		// An argv-preserving shim records the actual child exit status on POSIX.
		if err := os.WriteFile(s.path("mpv"), []byte(mpvShim), 0700); err != nil {
			return WatchResult{}, err
		}
		playerDir = s.dir
	}
	if strings.ContainsRune(playerDir, os.PathListSeparator) {
		return WatchResult{}, errors.New("player directory cannot be represented in PATH")
	}
	cmd.Env = append(cmd.Environ(), "PATH="+playerDir+string(os.PathListSeparator)+os.Getenv("PATH"), "ANI_REAL_MPV="+bin)
	if tracked {
		cmd.Env = append(cmd.Env, "ANI_WATCH_DIR="+s.dir)
	}
	if err := runTorrent(cmd); err != nil {
		return WatchResult{}, err
	}
	if runtime.GOOS != "windows" {
		data, err := os.ReadFile(s.path("exit"))
		if err != nil {
			return WatchResult{}, errors.New("webtorrent did not report the player exit status")
		}
		code, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil {
			return WatchResult{}, errors.New("ambiguous torrent player exit status")
		}
		if code != 0 {
			return WatchResult{}, fmt.Errorf("mpv exited with status %d", code)
		}
	}
	if !tracked {
		return WatchResult{}, nil
	}
	return s.result()
}

// WriteMpvTitleConfig writes a private mpv include for the release title.
// The caller owns the returned cleanup function.
func WriteMpvTitleConfig(title string) (path string, cleanup func(), ok bool) {
	s, err := newWatchSession(false)
	if err != nil {
		return "", nil, false
	}
	if err := s.writeConfig(title, false); err != nil {
		s.close()
		return "", nil, false
	}
	return s.path("player.conf"), s.close, true
}

func (s *watchSession) writeConfig(title string, tracked bool) error {
	var config strings.Builder
	if title != "" {
		title = strings.NewReplacer("\n", " ", "\r", " ", "\x00", " ").Replace(title)
		fmt.Fprintf(&config, "title=%%%d%%%s\nforce-media-title=%%%d%%%s\n", len(title), title, len(title), title)
	}
	if tracked {
		config.WriteString("script=watch.lua\n")
	}
	return os.WriteFile(s.path("player.conf"), []byte(config.String()), 0600)
}

const mpvShim = `#!/bin/sh
"$ANI_REAL_MPV" "$@"
rc=$?
printf '%s\n' "$rc" >> exit
exit "$rc"
`

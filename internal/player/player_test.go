package player

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteMpvTitleConfig(t *testing.T) {
	path, cleanup, ok := WriteMpvTitleConfig("release\nscript=bad")
	if !ok {
		t.Fatal("could not write title config")
	}
	defer cleanup()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "title=%18%release script=bad\nforce-media-title=%18%release script=bad\n" {
		t.Fatalf("title must stay one literal option value: %q, %v", data, err)
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cleanup failed: %v", err)
	}
}

func TestWatchResult(t *testing.T) {
	for _, tc := range []struct {
		name, report     string
		known            bool
		fraction         float64
		completed, fails bool
	}{
		{"missing", "", false, 0, false, false},
		{"truncated", `{"valid":true,`, false, 0, false, false},
		{"beginning", `{"valid":true,"duration":100,"position":0}`, true, 0, false, false},
		{"threshold", `{"valid":true,"duration":100,"position":90}`, true, .9, true, false},
		{"just below", `{"valid":true,"duration":100,"position":89.99}`, true, .8999, false, false},
		{"resumed at end", `{"valid":true,"duration":100,"position":100}`, true, 1, true, false},
		{"missing duration", `{"valid":true,"position":95}`, false, 0, false, false},
		{"zero duration", `{"valid":true,"duration":0,"position":0}`, false, 0, false, false},
		{"missing position", `{"valid":true,"duration":100}`, false, 0, false, false},
		{"negative position", `{"valid":true,"duration":100,"position":-1}`, false, 0, false, false},
		{"past duration", `{"valid":true,"duration":2,"position":100}`, false, 0, false, false},
		{"non-finite", `{"valid":true,"duration":1e999,"position":95}`, false, 0, false, false},
		{"ambiguous playlist", `{"valid":false,"duration":100,"position":95}`, false, 0, false, false},
		{"error after threshold", `{"valid":true,"failed":true,"duration":100,"position":99}`, false, 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &watchSession{t.TempDir()}
			if tc.report != "" {
				write(t, s.path("result"), tc.report, 0600)
			}
			w, err := s.result()
			if w.Known != tc.known || math.Abs(w.Fraction-tc.fraction) > 1e-8 || w.Completed() != tc.completed || (err != nil) != tc.fails {
				t.Errorf("got %+v, completed=%t, err=%v", w, w.Completed(), err)
			}
		})
	}
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func TestPlaybackFallbacks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixtures")
	}
	dir := t.TempDir()
	for _, name := range []string{"mpv", "other"} {
		write(t, filepath.Join(dir, name), `#!/bin/sh
printf '%s\n' "$@" > "$ARGS"
exit "${WANT_EXIT:-0}"
`, 0700)
	}
	args := filepath.Join(dir, "args")
	t.Setenv("ARGS", args)
	t.Setenv("PATH", dir)
	for _, tc := range []struct {
		name                                       string
		dry, tracked, wantRun, wantObserver, fails bool
		player                                     string
	}{
		{"dry run", true, true, false, false, false, "mpv"},
		{"non-mpv", false, true, true, false, false, "other"},
		{"missing telemetry", false, true, true, true, false, "mpv"},
		{"legacy no telemetry", false, false, true, false, false, "mpv"},
		{"nonzero exit", false, true, true, true, true, "mpv"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = os.Remove(args)
			t.Setenv("WANT_EXIT", "0")
			if tc.fails {
				t.Setenv("WANT_EXIT", "3")
			}
			var w WatchResult
			var err error
			if tc.tracked {
				w, err = RunTrackedPlayURL("--strange input", "title with spaces", "ref data", "sub path", tc.player, tc.dry)
			} else {
				err = RunPlayURL("--strange input", "title with spaces", "ref data", "sub path", tc.player, tc.dry)
			}
			if (err != nil) != tc.fails || w != (WatchResult{}) {
				t.Fatalf("got %+v, %v", w, err)
			}
			data, err := os.ReadFile(args)
			if !tc.wantRun {
				if !os.IsNotExist(err) {
					t.Fatal("dry run launched a player")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			s := string(data)
			if !strings.HasPrefix(s, "--force-media-title=title with spaces\n--referrer=ref data\n--sub-file=sub path\n") || !strings.HasSuffix(s, "--\n--strange input\n") || strings.Contains(s, "--script=") != tc.wantObserver {
				t.Fatal(s)
			}
			if _, path, ok := strings.Cut(s, "--script="); ok {
				p, _, _ := strings.Cut(path, "\n")
				if _, err := os.Stat(filepath.Dir(p)); !os.IsNotExist(err) {
					t.Fatalf("temp dir not cleaned: %s", p)
				}
			}
		})
	}
	if _, err := RunTrackedPlayURL("", "", "", "", "", true); err == nil {
		t.Error("accepted empty stream")
	}
	if _, err := RunTrackedPlay("magnet:?local", "", "on-exit", true); err == nil {
		t.Error("accepted non-player webtorrent flag")
	}
	if _, err := RunTrackedPlay("--on-done=anything", "", "mpv", true); err == nil {
		t.Error("accepted webtorrent option as media")
	}
}

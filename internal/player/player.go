// Package player runs the streaming player (webtorrent) and downloader (aria2c).
package player

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
)

// RunPlay streams the release via webtorrent without measuring it.
func RunPlay(magnet, title, player string, dryRun bool) error {
	_, err := playTorrent(magnet, title, player, dryRun, false)
	return err
}

// RunPlayURL plays a direct stream without measuring it.
func RunPlayURL(streamURL, title, referer, subURL, player string, dryRun bool) error {
	_, err := playURL(streamURL, title, referer, subURL, player, dryRun, false)
	return err
}

// RunDownload fetches the release via aria2c, exiting after download (--seed-time=0).
func RunDownload(magnet, dir string, dryRun bool) error {
	if dir == "" {
		dir = "."
	}
	if magnet == "" {
		return fmt.Errorf("release has no magnet URI")
	}
	cmd := exec.Command("aria2c", "--seed-time=0", "--dir="+dir, "--summary-interval=0", magnet)
	return RunWithSignals(cmd, dryRun)
}

// CopyToClipboard copies text to the system clipboard via the platform tool
// (pbcopy on macOS, clip on Windows, xclip on Linux). Returns an error if the
// tool is missing or the copy fails.
func CopyToClipboard(text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	case "windows":
		cmd = exec.Command("clip")
	default:
		cmd = exec.Command("xclip", "-selection", "clipboard")
	}
	w, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("clipboard: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("clipboard: start %s: %w", cmd.Args[0], err)
	}
	if _, err := w.Write([]byte(text)); err != nil {
		return fmt.Errorf("clipboard: write: %w", err)
	}
	w.Close()
	return cmd.Wait()
}

// RunWithSignals runs cmd with inherited stdio and forwards SIGINT/SIGTERM so
// Ctrl-C tears down webtorrent/aria2c cleanly. When dryRun is true it prints
// the command (quoted) and returns without running it.
func RunWithSignals(cmd *exec.Cmd, dryRun bool) error {
	if dryRun {
		fmt.Fprintf(os.Stderr, "DEBUG exec %s\n", ShellQuote(cmd.Args))
		return nil
	}
	return runWithSignals(cmd, func(sig os.Signal) error { return cmd.Process.Signal(sig) })
}

func runWithSignals(cmd *exec.Cmd, forward func(os.Signal) error) error {
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", cmd.Args[0], err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case sig := <-sigCh:
		_ = forward(sig)
		<-done
		return fmt.Errorf("interrupted: %v", sig)
	case err := <-done:
		return err
	}
}

// ShellQuote joins args into a single shell-quoted command line (each arg in
// single quotes, inner ' escaped) so printed commands are copy-paste-runnable.
func ShellQuote(args []string) string {
	var b strings.Builder
	for i, a := range args {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte('\'')
		b.WriteString(strings.ReplaceAll(a, "'", `'\''`))
		b.WriteByte('\'')
	}
	return b.String()
}

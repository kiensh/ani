//go:build unix

package player

import (
	"os"
	"os/exec"
	"syscall"
)

// webtorrent starts a shell and player of its own. Forward interruption to
// the entire playback, not just the CLI that started it.
func runTorrent(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err := runWithSignals(cmd, func(sig os.Signal) error { return syscall.Kill(-cmd.Process.Pid, sig.(syscall.Signal)) })
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
	return err
}

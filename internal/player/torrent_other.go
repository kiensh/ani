//go:build !unix

package player

import "os/exec"

func runTorrent(cmd *exec.Cmd) error { return RunWithSignals(cmd, false) }

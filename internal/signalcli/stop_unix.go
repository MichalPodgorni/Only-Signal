//go:build !windows

package signalcli

import (
	"io"
	"os/exec"
	"syscall"
)

func stopGently(cmd *exec.Cmd, _ io.Closer) {
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
}

// endWithUs has nothing to do here: systemd stops everything that belongs to the service.
func endWithUs(*exec.Cmd) error { return nil }

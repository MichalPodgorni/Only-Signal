//go:build !windows

package main

import (
	"context"
	"os/exec"
	"syscall"

	"only-signal/internal/config"
)

const defaultCommand = "" // shows the help

func openBrowser(url string) error { return exec.Command("xdg-open", url).Run() }

// privateFiles makes everything written from here on readable by this user only.
func privateFiles() { syscall.Umask(0o077) }

func beforeExit() {}

func findSignalCLI(_ context.Context, cfg *config.Config) ([]string, error) {
	return []string{cfg.SignalCLI}, nil
}

//go:build !windows

package app

import (
	"context"
	"os/exec"
	"time"
)

func desktopNotice(title, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "notify-send", "--app-name=only-signal", title, text).Run()
}

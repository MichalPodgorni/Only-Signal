package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"only-signal/internal/config"
	"only-signal/internal/fetch"
	"only-signal/internal/i18n"
)

const defaultCommand = "start" // what a double-click does

// signal-cli has no Windows program of its own, only a Java one.
var (
	signalCLI = fetch.Archive{
		Name:   "signal-cli-0.14.11",
		URL:    "https://github.com/AsamK/signal-cli/releases/download/v0.14.11/signal-cli-0.14.11.tar.gz",
		SHA256: "8653c5eb2b6ca7ba7561a198142b5534b7aa082460e4080afa2968948d969c77",
	}
	java = fetch.Archive{
		Name:   "java-25.0.5.1",
		URL:    "https://github.com/adoptium/temurin25-binaries/releases/download/jdk-25.0.5.1%2B2/OpenJDK25U-jre_x64_windows_hotspot_25.0.5.1_2.zip",
		SHA256: "3260a1b9899f30ac80d737daafc053042c525249f52d066101fbf81d78d73f25",
	}
)

func openBrowser(url string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

// privateFiles has nothing to do: the user's own folders are already closed to others.
func privateFiles() {}

// beforeExit keeps an error readable when the window would close right after it.
func beforeExit() {
	if len(os.Args) > 1 {
		return
	}
	fmt.Fprint(os.Stderr, "\n"+i18n.T("Press Enter to close this window."))
	_, _ = fmt.Scanln()
}

func findSignalCLI(ctx context.Context, cfg *config.Config) ([]string, error) {
	if cfg.SignalCLI != "signal-cli" {
		return []string{cfg.SignalCLI}, nil
	}
	tools := filepath.Join(cfg.DataDir, "tools")
	var dirs []string
	for _, a := range []fetch.Archive{java, signalCLI} {
		dir, err := a.Ensure(ctx, tools, func() {
			fmt.Fprintln(os.Stderr, i18n.T("First start: downloading %s. This can take a few minutes...", a.Name))
		})
		if err != nil {
			return nil, err
		}
		dirs = append(dirs, dir)
	}
	return []string{
		filepath.Join(dirs[0], "bin", "java.exe"), "--enable-native-access=ALL-UNNAMED",
		// Windows would otherwise pick an old character set, and lose emoji.
		"-Dfile.encoding=UTF-8", "-Dstdin.encoding=UTF-8", "-Dstdout.encoding=UTF-8", "-Dstderr.encoding=UTF-8",
		"-cp", filepath.Join(dirs[1], "lib", "*"), "org.asamk.signal.Main",
	}, nil
}

// Command only-signal brings WhatsApp, Messenger, Instagram, Telegram and Discord chats into Signal.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"

	"only-signal/internal/app"
	"only-signal/internal/config"
)

var version = "dev"

const usage = `only-signal: your WhatsApp, Messenger, Instagram, Telegram and Discord chats, inside Signal

  only-signal run       start the bridge
  only-signal open      open the control panel in your browser
  only-signal status    show whether everything works (--json for programs)
  only-signal url       print a link to the control panel (works once, for 2 minutes)
  only-signal version   print the version

On Windows, opening only-signal.exe starts the bridge and the control panel.

Options:
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "only-signal:", err)
		beforeExit()
		os.Exit(1)
	}
}

func run() error {
	configFile, dataDir, err := config.DefaultDirs()
	if err != nil {
		return err
	}
	flag.StringVar(&configFile, "config", configFile, "settings file")
	flag.StringVar(&dataDir, "data", dataDir, "folder for accounts and databases")
	asJSON := flag.Bool("json", false, "for status: write it for programs")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage); flag.PrintDefaults() }
	command, err := parse(flag.CommandLine, os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		flag.Usage()
		os.Exit(2)
	}
	switch command {
	case "version":
		fmt.Println(version)
		return nil
	case "run", "open", "url", "start", "status":
	default:
		flag.Usage()
		os.Exit(2)
	}
	cfg, err := config.Load(configFile, dataDir)
	if err != nil {
		return err
	}
	switch command {
	case "status":
		return printStatus(cfg, *asJSON, os.Stdout)
	case "url", "open":
		link, err := panelLink(cfg)
		if err != nil {
			return err
		}
		if command == "url" {
			fmt.Println(link)
			return nil
		}
		return openBrowser(link)
	case "start": // run, then open. If it already runs, only open.
		link, err := panelLink(cfg)
		if err == nil {
			return openBrowser(link)
		} else if !errors.Is(err, app.ErrNotRunning) {
			return err
		}
		return serve(cfg, func(a *app.App) { _ = openBrowser(oneTimeLink(cfg, a.LaunchCode())) })
	}
	return serve(cfg, func(*app.App) {})
}

// parse reads the options, which may come before or after the command.
func parse(flags *flag.FlagSet, args []string) (command string, err error) {
	if err = flags.Parse(args); err != nil {
		return "", err
	}
	if flags.NArg() == 0 {
		return defaultCommand, nil
	}
	command = flags.Arg(0)
	if err = flags.Parse(flags.Args()[1:]); err == nil && flags.NArg() > 0 {
		err = fmt.Errorf("don't know what to do with %q", flags.Arg(0))
	}
	return command, err
}

// oneTimeLink opens the panel. The part after # stays in the browser and is never
// sent over the network; the page swaps it for the password, and then it is spent.
func oneTimeLink(cfg *config.Config, code string) string {
	return "http://" + cfg.Listen + "/#" + code
}

// panelLink asks the running bridge for a one-time link. The password itself never
// appears on a command line, where other users of the computer could read it.
func panelLink(cfg *config.Config) (string, error) {
	p, err := connectPanel(cfg)
	if err != nil {
		return "", err
	}
	var launch struct{ Code string }
	if err := p.get(http.MethodPost, "/api/launch", &launch); err != nil || launch.Code == "" {
		return "", errors.Join(errors.New("could not open the panel"), err)
	}
	return oneTimeLink(cfg, launch.Code), nil
}

// panel is a running bridge that has proved it is ours.
type panel struct {
	client      *http.Client
	base, token string
}

func (p *panel) get(method, path string, out any) error {
	return getJSON(p.client, method, p.base+path, p.token, out)
}

func connectPanel(cfg *config.Config) (*panel, error) {
	token, err := app.ReadPanelToken(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	base := "http://" + cfg.Listen
	client := &http.Client{Timeout: 5 * time.Second}

	// Whatever listens on the port must prove it knows the password before it is
	// sent anything: another program may have taken the port while the bridge was off.
	challenge := rand.Text()
	var proof struct{ Proof string }
	if err := getJSON(client, http.MethodGet, base+"/api/proof?challenge="+challenge, "", &proof); err != nil {
		if unreachable := (*url.Error)(nil); errors.As(err, &unreachable) {
			return nil, app.ErrNotRunning
		}
	}
	if !hmac.Equal([]byte(proof.Proof), []byte(app.Proof(token, challenge))) {
		return nil, errors.New("another program is using " + cfg.Listen + ", so it was not trusted. If you just updated only-signal, restart it")
	}
	return &panel{client, base, token}, nil
}

func getJSON(client *http.Client, method, url, token string, out any) error {
	req, err := http.NewRequest(method, url, strings.NewReader("{}"))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

func serve(cfg *config.Config, started func(*app.App)) error {
	privateFiles()
	level, err := zerolog.ParseLevel(cfg.LogLevel)
	if err != nil {
		return fmt.Errorf("log_level: %w", err)
	}
	out, err := os.Stderr.Stat()
	plain := err != nil || out.Mode()&os.ModeCharDevice == 0 // a file or the system log
	log := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: time.DateTime, NoColor: plain}).Level(level).With().Timestamp().Logger()
	zerolog.DefaultContextLogger = &log

	// Taking the port first also stops a second copy from using the same accounts.
	listener, err := app.Listen(cfg.Listen)
	if err != nil {
		return err
	}
	// Only after taking the port: a second copy that can't start must not change
	// the password of the one that runs.
	token, err := app.NewPanelToken(cfg.DataDir)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	signalCLI, err := findSignalCLI(ctx, cfg)
	if err != nil {
		return err
	}
	a, err := app.New(cfg, log)
	if err != nil {
		return err
	}
	a.Signal.Command = signalCLI
	srv := &http.Server{Handler: a.Handler(token), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			log.Err(err).Msg("Control panel stopped")
		}
	}()
	fmt.Fprintln(os.Stderr, "only-signal is running. Open the control panel with: only-signal open")
	started(a)
	err = a.Run(ctx)
	_ = srv.Close()
	return err
}

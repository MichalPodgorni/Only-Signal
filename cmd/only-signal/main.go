// Command only-signal brings WhatsApp, Messenger, Instagram, Telegram and Discord chats into Signal.
package main

import (
	"bytes"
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
	"only-signal/internal/i18n"
)

var version = "dev"

var usage = i18n.N(`only-signal: your WhatsApp, Messenger, Instagram, Telegram and Discord chats, inside Signal

  only-signal run       start the bridge
  only-signal open      open the control panel in your browser
  only-signal status    show whether everything works (--json for programs)
  only-signal url       print a link to the control panel (works once, for 2 minutes)
  only-signal tell      send yourself a message from the bot: only-signal tell "Backup done"
  only-signal version   print the version

On Windows, opening only-signal.exe starts the bridge and the control panel.

Options:
`)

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
	flag.StringVar(&configFile, "config", configFile, i18n.N("settings file"))
	flag.StringVar(&dataDir, "data", dataDir, i18n.N("folder for accounts and databases"))
	asJSON := flag.Bool("json", false, i18n.N("for status: write it for programs"))
	flag.Usage = func() {
		i18n.Set(config.Language(configFile))
		flag.VisitAll(func(f *flag.Flag) { f.Usage = i18n.T(f.Usage) })
		fmt.Fprint(os.Stderr, i18n.T(usage))
		flag.PrintDefaults()
	}
	command, text, err := parse(flag.CommandLine, os.Args[1:])
	i18n.Set(config.Language(configFile))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		flag.Usage()
		os.Exit(2)
	}
	switch command {
	case "version":
		fmt.Println(version)
		return nil
	case "run", "open", "url", "start", "status", "tell":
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
	case "tell":
		return tell(cfg, text)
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

// parse reads the options, which may come before or after the command. Only "tell" takes
// a text as well.
func parse(flags *flag.FlagSet, args []string) (command, text string, err error) {
	if err = flags.Parse(args); err != nil {
		return "", "", err
	}
	if flags.NArg() == 0 {
		return defaultCommand, "", nil
	}
	command = flags.Arg(0)
	if err = flags.Parse(flags.Args()[1:]); err != nil {
		return command, "", err
	}
	text = strings.TrimSpace(strings.Join(flags.Args(), " "))
	if command == "tell" && text == "" {
		err = i18n.Error("what should I tell you? For example: only-signal tell \"Backup done\"")
	} else if command != "tell" && text != "" {
		err = i18n.Errorf("don't know what to do with %q", flags.Arg(0))
	}
	return command, text, err
}

// tell has the running bridge send its owner a message.
func tell(cfg *config.Config, text string) error {
	p, err := connectPanel(cfg)
	if err != nil {
		return err
	}
	p.client.Timeout = app.TellLimit + 10*time.Second
	var done struct{ OK bool }
	if err = p.call(http.MethodPost, "/api/tell", map[string]string{"text": text}, &done); err != nil {
		return i18n.Errorf("could not send it: %w", err)
	}
	return nil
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
	if err := p.call(http.MethodPost, "/api/launch", nil, &launch); err != nil || launch.Code == "" {
		return "", errors.Join(i18n.Error("could not open the panel"), err)
	}
	return oneTimeLink(cfg, launch.Code), nil
}

// panel is a running bridge that has proved it is ours.
type panel struct {
	client      *http.Client
	base, token string
}

func (p *panel) call(method, path string, in map[string]string, out any) error {
	return callJSON(p.client, method, p.base+path, p.token, in, out)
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
	if err := callJSON(client, http.MethodGet, base+"/api/proof?challenge="+challenge, "", nil, &proof); err != nil {
		if unreachable := (*url.Error)(nil); errors.As(err, &unreachable) {
			return nil, app.ErrNotRunning
		}
	}
	if !hmac.Equal([]byte(proof.Proof), []byte(app.Proof(token, challenge))) {
		return nil, i18n.Errorf("another program is using %s, so it was not trusted. If you just updated only-signal, restart it", cfg.Listen)
	}
	return &panel{client, base, token}, nil
}

func callJSON(client *http.Client, method, url, token string, in map[string]string, out any) error {
	if in == nil {
		in = map[string]string{}
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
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
	answer := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var why struct{ Error string }
		if answer.Decode(&why) != nil || why.Error == "" {
			why.Error = resp.Status
		}
		return errors.New(why.Error)
	}
	return answer.Decode(out)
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
	fmt.Fprintln(os.Stderr, i18n.T("only-signal is running. Open the control panel with: only-signal open"))
	started(a)
	err = a.Run(ctx)
	_ = srv.Close()
	return err
}

// Package app ties the networks, Signal and the control panel together.
package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	discord "go.mau.fi/mautrix-discord/pkg/connector"
	meta "go.mau.fi/mautrix-meta/pkg/connector"
	instagram "go.mau.fi/mautrix-meta/pkg/igconnector"
	telegram "go.mau.fi/mautrix-telegram/pkg/connector"
	whatsapp "go.mau.fi/mautrix-whatsapp/pkg/connector"
	"go.mau.fi/util/dbutil"
	_ "go.mau.fi/util/dbutil/litestream" // registers the SQLite driver
	"gopkg.in/yaml.v3"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/bridgeconfig"
	"maunium.net/go/mautrix/bridgev2/commands"
	"maunium.net/go/mautrix/bridgev2/status"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"only-signal/internal/config"
	"only-signal/internal/front"
	"only-signal/internal/i18n"
	"only-signal/internal/signalcli"
)

// DisplayNames are the names shown to people.
var DisplayNames = front.Names

type App struct {
	Config *config.Config
	Log    zerolog.Logger
	Hub    *front.Hub
	Signal *signalcli.Client

	// starting is held while networks are added, started or stopped.
	starting sync.Mutex
	// changing is held while the settings file is changed.
	changing sync.Mutex

	mu        sync.Mutex
	networks  map[string]*network
	started   bool
	pairCode  string
	pairTries map[string]int // wrong guesses per sender
	linkURI   string
	linkErr   string
	logins    map[string]*loginSession
	// launchCodes are one-time codes for opening the panel, with when they expire.
	launchCodes map[string]time.Time

	signalReady chan struct{}
	// ready closes once messages from Signal have somewhere to go. signal-cli hands
	// over everything it missed as soon as it starts, which is before that.
	ready     chan struct{}
	readyOnce sync.Once

	// accountWait and accountTimer belong to findAccount. setupUsed is when the panel
	// last did something with the bot's Signal account.
	accountWait  time.Duration
	accountTimer *time.Timer
	setupUsed    time.Time
	// signalDown counts the minutes in which signal-cli didn't work.
	signalDown int
	// notice shows a notification on this computer.
	notice func(title, text string)
	// checkTelegramKey asks Telegram whether it knows a key.
	checkTelegramKey func(ctx context.Context, id int, hash string) error
	// giveUp ends all waiting for Signal.
	giveUp context.CancelFunc
}

type network struct {
	name   string
	bridge *bridgev2.Bridge
	conn   *front.Connector
	state  status.BridgeStateEvent
	detail string
	err    error
	// downSince is when the connection was lost, zero while it works. warned is
	// whether the owner has been told.
	downSince time.Time
	warned    bool
}

const (
	settingOwner   = "owner"
	settingAccount = "account"
)

func New(cfg *config.Config, log zerolog.Logger) (*App, error) {
	signalDir := filepath.Join(cfg.DataDir, "signal")
	if err := os.MkdirAll(signalDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	store, err := front.OpenStore(filepath.Join(cfg.DataDir, "only-signal.db"))
	if err != nil {
		return nil, err
	}
	media, err := front.NewMedia(cfg.DataDir, signalDir)
	if err != nil {
		return nil, err
	}
	a := &App{
		Config: cfg, Log: log,
		networks:    map[string]*network{},
		logins:      map[string]*loginSession{},
		launchCodes: map[string]time.Time{},
		signalReady: make(chan struct{}, 1),
		ready:       make(chan struct{}),
		notice:      desktopNotice,

		checkTelegramKey: checkTelegramKey,
	}
	a.Signal = &signalcli.Client{Command: []string{cfg.SignalCLI}, ConfigDir: signalDir, Log: log}
	a.Hub = &front.Hub{Signal: a.Signal, Store: store, Media: media, Log: log}
	a.Hub.Stopping, a.giveUp = context.WithCancel(context.Background())
	a.Signal.OnMessage = func(account string, env *signalcli.Envelope) {
		<-a.ready
		a.Hub.HandleEnvelope(account, env)
	}
	a.Signal.OnStart = a.wake
	a.Hub.OnControl = a.handleControl
	a.Hub.OnRoomCommand = a.handleRoomCommand
	a.Hub.OnStranger = a.handlePairing
	a.Hub.OnBlocked = a.notifyBlocked
	a.newPairCode()
	return a, nil
}

// Run blocks until ctx ends.
func (a *App) Run(ctx context.Context) error {
	if err := a.addNetworks(ctx); err != nil {
		return err
	}
	var wg sync.WaitGroup
	// Signal stops last, so that what the networks still hand over can be delivered.
	signalCtx, stopSignal := context.WithCancel(context.WithoutCancel(ctx))
	defer stopSignal()
	wg.Go(func() { a.Signal.Run(signalCtx) })
	sweep := time.NewTicker(10 * time.Minute)
	defer sweep.Stop()
	watch := time.NewTicker(time.Minute)
	defer watch.Stop()
	for {
		select {
		case <-a.signalReady:
			if err := a.refreshIdentity(ctx); errors.Is(err, front.ErrAway) {
				a.Log.Warn().Msg("signal-cli didn't load the bot's account, trying again later")
				a.findAccount()
				continue
			} else if err != nil {
				a.Log.Err(err).Msg("Failed to read the Signal account")
				time.AfterFunc(5*time.Second, a.wake)
				continue
			}
			a.accountFound()
			a.startNetworks(ctx)
			a.awaitConnections(ctx, 30*time.Second)
			a.readyOnce.Do(func() { close(a.ready) })
		case <-sweep.C:
			a.Hub.Media.Sweep(time.Hour)
			if err := a.Hub.Store.Prune(ctx, 90*24*time.Hour); err != nil {
				a.Log.Err(err).Msg("Failed to clean up the database")
			}
			if err := a.sweepPictures(ctx); err != nil {
				a.Log.Err(err).Msg("Failed to clean up old pictures")
			}
		case <-watch.C:
			a.warnAboutOutages(ctx, time.Now())
			a.noticeSignalDown(a.Signal.LastError())
		case <-ctx.Done():
			a.accountFound() // stops looking for it
			a.stopNetworks()
			a.readyOnce.Do(func() { close(a.ready) })
			stopSignal()
			wg.Wait()
			return a.Hub.Store.Close()
		}
	}
}

// notifyBlocked uses a desktop notification, as Signal is what isn't working.
func (a *App) notifyBlocked() {
	go a.notice(i18n.T("Messages are on hold"), i18n.T("Signal needs you to confirm something. Open the only-signal control panel."))
}

// noticeSignalDown is called every minute. When signal-cli keeps failing, such as after
// Signal stopped accepting its version, no warning can reach the owner's phone.
func (a *App) noticeSignalDown(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err == nil {
		a.signalDown = 0
		return
	}
	if a.signalDown++; a.signalDown == 5 {
		go a.notice(i18n.T("Messages are on hold"), i18n.T("signal-cli doesn't work. Open the only-signal control panel.")+"\n"+err.Error())
	}
}

// findAccount starts signal-cli again after a while. It looks for its accounts only when
// it starts, and leaves out those it can't check with Signal's server, so it never
// notices that the internet connection works again. The pauses get longer, as the
// account may also be gone for good.
func (a *App) findAccount() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.accountWait = min(max(2*a.accountWait, 5*time.Second), 5*time.Minute)
	if a.accountTimer != nil {
		a.accountTimer.Stop()
	}
	a.accountTimer = time.AfterFunc(a.accountWait, func() {
		a.mu.Lock()
		busy := time.Since(a.setupUsed) < 10*time.Minute
		a.mu.Unlock()
		if busy { // a new account is being set up right now
			a.findAccount()
			return
		}
		a.Signal.Restart()
	})
}

func (a *App) accountFound() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.accountWait = 0
	if a.accountTimer != nil {
		a.accountTimer.Stop()
	}
}

// wake makes Run look at the Signal account again.
func (a *App) wake() {
	select {
	case a.signalReady <- struct{}{}:
	default:
	}
}

// awaitConnections gives networks a moment to connect, so that messages written while
// the computer was off aren't refused just because they came in first.
func (a *App) awaitConnections(ctx context.Context, limit time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for _, name := range a.switchedOn() {
		for {
			if _, err := a.login(ctx, name); err != nil {
				break
			}
			a.mu.Lock()
			state := a.networks[name].state
			a.mu.Unlock()
			if state != "" && state != status.StateConnecting {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
}

func (a *App) connectorFor(name string) (bridgev2.NetworkConnector, map[string]any) {
	switch name {
	case "whatsapp":
		return &whatsapp.WhatsAppConnector{}, map[string]any{
			"displayname_template":    fmt.Sprintf(`{{or .FullName .BusinessName .PushName .Phone .RedactedPhone %q}}`, i18n.T("Unknown")),
			"enable_status_broadcast": false,
			"history_sync":            map[string]any{"max_initial_conversations": 0},
		}
	case "messenger":
		return &meta.MetaConnector{}, map[string]any{"thread_backfill": map[string]any{"batch_count": 0}}
	case "instagram":
		return &instagram.IGConnector{}, nil
	case "telegram":
		return &telegram.TelegramConnector{}, map[string]any{
			"api_id": a.Config.TelegramAPIID, "api_hash": a.Config.TelegramAPIHash,
			"sync": map[string]any{"create_limit": 0, "login_sync_limit": 0},
			// Signal can't play most of them, but it can show moving pictures.
			"animated_sticker": map[string]any{"convert_from_webm": true},
		}
	case "discord":
		return &discord.DiscordConnector{}, map[string]any{
			"guilds":                 map[string]any{"bridging_guild_ids": a.Config.DiscordServers},
			"custom_emoji_reactions": false,
			"channel_name_template":  "{{if and .IsGuildChannel (not .IsCategory)}}#{{end}}{{.Name}}{{if .GuildName}}, {{.GuildName}}{{end}}",
		}
	}
	panic("unknown network " + name)
}

// catchUp is for networks that don't hand over by themselves what was written while the
// bridge was off. WhatsApp always does. The limits are per chat. In a chat that was
// never shown, 1 means what comes along anyway, without asking the network for more:
// Telegram hands over new chats by itself, and Discord would have to be asked about
// every chat there is.
var catchUp = map[string]bridgeconfig.BackfillConfig{
	"messenger": {Enabled: true, MaxCatchupMessages: 500, MaxInitialMessages: 1},
	"instagram": {Enabled: true, MaxCatchupMessages: 500, MaxInitialMessages: 1},
	"telegram":  {Enabled: true, MaxCatchupMessages: 500},
	"discord":   {Enabled: true, MaxCatchupMessages: 500},
}

func (a *App) addNetwork(ctx context.Context, name string, connector bridgev2.NetworkConnector, overrides map[string]any) error {
	// Start from the connector's own documented defaults, then change only what we need.
	example, target, _ := connector.GetConfig()
	if target != nil {
		if err := yaml.Unmarshal([]byte(example), target); err != nil {
			return fmt.Errorf("default settings: %w", err)
		}
		if overrides != nil {
			raw, err := yaml.Marshal(overrides)
			if err != nil {
				return err
			}
			if err = yaml.Unmarshal(raw, target); err != nil {
				return fmt.Errorf("settings: %w", err)
			}
		}
	}
	log := a.Log.With().Str("network", name).Logger()
	db, err := dbutil.NewFromConfig("only-signal/"+name, dbutil.Config{PoolConfig: dbutil.PoolConfig{
		Type: "sqlite3-fk-wal", URI: "file:" + filepath.ToSlash(filepath.Join(a.Config.DataDir, name+".db")) + "?_txlock=immediate",
		MaxOpenConns: 5, MaxIdleConns: 1,
	}}, dbutil.ZeroLogger(log))
	if err != nil {
		return err
	}
	n := &network{name: name}
	// Telegram goes on from its own bookmark, which is past everything the engine has got.
	n.conn = &front.Connector{Hub: a.Hub, Network: name, CatchesUp: catchUp[name].Enabled && name != "telegram"}
	n.conn.OnStatus = func(state *status.BridgeState) { a.onStatus(n, state) }
	n.conn.Failed = func() error {
		a.mu.Lock()
		defer a.mu.Unlock()
		return n.err
	}
	admin := bridgeconfig.PermissionLevelAdmin
	n.bridge = bridgev2.NewBridge("", db, log, &bridgeconfig.BridgeConfig{
		// Connectors insist on the engine's command processor, but a message can't
		// start with this, so it is never used. Commands are handled in commands.go.
		CommandPrefix:         "\x00only-signal",
		PrivateChatPortalMeta: true,
		PortalEventBuffer:     64,
		Backfill:              catchUp[name],
		// Connections get lost for a moment now and then. What the owner writes waits.
		SendReconnectWait: time.Minute,
		// Some networks give up after a while, and would stay off until a restart.
		UnknownErrorAutoReconnect:     5 * time.Minute,
		UnknownErrorMaxAutoReconnects: math.MaxInt,
		Permissions:                   bridgeconfig.PermissionConfig{string(front.OwnerMXID): &admin},
	}, n.conn, connector, commands.NewProcessor)
	a.Hub.AddConnector(n.conn)
	a.mu.Lock()
	a.networks[name] = n
	a.mu.Unlock()
	return nil
}

// startNetworks connects once there is somewhere to deliver messages to. Before
// that, anything received would be lost.
func (a *App) startNetworks(ctx context.Context) {
	if !a.paired() {
		return
	}
	a.starting.Lock()
	defer a.starting.Unlock()
	a.mu.Lock()
	if a.started {
		a.mu.Unlock()
		return
	}
	a.started = true
	a.mu.Unlock()
	for _, n := range a.prepared() {
		a.startNetwork(ctx, n)
	}
	a.Hub.ReportMissed(ctx)
}

func (a *App) startNetwork(ctx context.Context, n *network) {
	if _, ok := a.Hub.Since(ctx, n.name); !ok {
		a.connectedNow(ctx, n.name)
	}
	if err := n.bridge.Start(a.Log.WithContext(ctx)); err != nil {
		a.Log.Err(err).Str("network", n.name).Msg("Failed to start network")
		a.mu.Lock()
		n.err = err
		a.mu.Unlock()
		go a.tell(ctx, i18n.T("⚠️ %s could not be started, so its messages don't reach you. Restarting only-signal may help.", DisplayNames[n.name])+reason(err.Error()))
	}
}

// reason is why something went wrong, below the news that it did.
func reason(why string) string {
	return "\n\n" + i18n.T("Reason: %s", i18n.Library(why))
}

// connectedNow keeps everything older than this moment out of Signal. The few minutes
// are for clocks that differ.
func (a *App) connectedNow(ctx context.Context, name string) {
	if err := a.Hub.SetSince(ctx, name, time.Now().Add(-10*time.Minute)); err != nil {
		a.Log.Err(err).Str("network", name).Msg("Failed to note when the network was connected")
	}
}

// sweepPictures deletes the pictures that contacts and groups have replaced. The engine
// only ever adds new ones.
func (a *App) sweepPictures(ctx context.Context) error {
	if !a.isStarted() {
		return nil
	}
	used, err := a.Hub.Store.Pictures(ctx)
	if err != nil {
		return err
	}
	for _, name := range config.AllNetworks {
		n := a.network(name)
		if n == nil || n.err != nil {
			if _, err := os.Stat(filepath.Join(a.Config.DataDir, name+".db")); err == nil {
				return nil // switched off, but it may need its pictures later
			}
			continue
		}
		rows, err := n.bridge.DB.Query(ctx, `SELECT avatar_mxc FROM ghost UNION SELECT avatar_mxc FROM portal`)
		pictures, err := dbutil.NewRowIterWithError(rows, dbutil.ScanSingleColumn[id.ContentURIString], err).AsList()
		if err != nil {
			return err
		}
		for _, uri := range pictures {
			used[uri] = true
		}
	}
	a.Hub.Media.SweepPictures(used)
	return nil
}

func (a *App) network(name string) *network {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.networks[name]
}

// refreshIdentity picks up the bot's account and the remembered owner. If signal-cli
// doesn't have the account that was used before, the error is ErrAway.
func (a *App) refreshIdentity(ctx context.Context) error {
	var accounts []signalcli.Account
	if err := a.Hub.Signal.Call(ctx, "listAccounts", map[string]any{}, &accounts); err != nil {
		return err
	}
	wanted := a.Hub.Store.Get(ctx, settingAccount)
	var chosen signalcli.Account
	for _, acc := range accounts {
		if acc.ID() == wanted || acc.ACI != "" && acc.ACI == wanted {
			chosen = acc
		}
	}
	found := chosen.ID() != ""
	if !found && len(accounts) > 0 {
		chosen = accounts[0]
	}
	owner := a.Hub.Store.Get(ctx, settingOwner)
	if chosen.ID() == "" && wanted != "" {
		if known, _ := a.Hub.Identity(); known.ID() == "" {
			known.ACI = wanted
			if strings.HasPrefix(wanted, "+") {
				known = signalcli.Account{Number: wanted}
			}
			a.Hub.SetIdentity(known, owner)
		}
		a.Hub.SetAway(true)
		return front.ErrAway
	}
	if !found && chosen.ID() != "" && wanted != "" {
		// A different account isn't in any of the groups, so every chat gets a new one.
		if err := a.Hub.Store.ForgetGroups(ctx); err != nil {
			return err
		}
	}
	if chosen.ID() != "" && chosen.ID() != wanted {
		if err := a.Hub.Store.Set(ctx, settingAccount, chosen.ID()); err != nil {
			return err
		}
	}
	a.Hub.SetIdentity(chosen, owner)
	a.Hub.SetAway(false)
	return nil
}

func (a *App) paired() bool {
	account, owner := a.Hub.Identity()
	return account.ID() != "" && owner != ""
}

func (a *App) newPairCode() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pairCode, a.pairTries = rand.Text()[:8], map[string]int{}
}

// maxPairTries is how many wrong codes one Signal account may send. Guessing one of
// 32^8 codes is hopeless anyway; this only stops anyone from trying all day.
const maxPairTries = 10

// handlePairing makes whoever sends the code from the control panel the owner.
// Wrong guesses are counted per sender and never change the code, or a stranger
// could keep the real owner from pairing.
func (a *App) handlePairing(ctx context.Context, env *signalcli.Envelope) {
	guess := strings.ToUpper(strings.TrimSpace(env.DataMessage.Message))
	if len(guess) != 8 {
		return
	}
	a.mu.Lock()
	if len(a.pairTries) > 10000 { // many accounts: keep memory bounded
		a.pairTries = map[string]int{}
	}
	tries := a.pairTries[env.SourceUUID]
	ok := tries < maxPairTries && subtle.ConstantTimeCompare([]byte(guess), []byte(a.pairCode)) == 1
	if !ok {
		a.pairTries[env.SourceUUID] = tries + 1
	}
	a.mu.Unlock()
	if !ok {
		return
	}
	account, _ := a.Hub.Identity()
	if env.SourceUUID == account.ACI {
		return
	}
	err := a.Hub.Store.ForgetGroups(ctx) // again, in case one was being made during unpair
	if err == nil {
		err = a.Hub.Store.Set(ctx, settingOwner, env.SourceUUID)
	}
	if err != nil {
		a.Log.Err(err).Msg("Failed to save the owner")
		return
	}
	a.newPairCode()
	a.Hub.SetIdentity(account, env.SourceUUID)
	// Until now the bot had to be findable by number, or the code could not be sent.
	a.setFindable(ctx, false)
	go a.tell(ctx, i18n.T("✅ Paired. Only you can use this bridge.\n\nConnect your accounts in the control panel on your computer, then send help here to see what I can do."))
	a.wake()
}

func (a *App) setFindable(ctx context.Context, findable bool) {
	account, _ := a.Hub.Identity()
	err := a.Hub.Signal.Call(ctx, "updateAccount", map[string]any{
		"account": account.ID(), "discoverableByNumber": findable, "numberSharing": findable,
	}, nil)
	if err != nil {
		a.Log.Warn().Err(err).Msg("Could not change who can find the bot's phone number")
	}
}

// unpair forgets the owner and their groups, so that another Signal account can pair.
func (a *App) unpair(ctx context.Context) error {
	account, owner := a.Hub.Identity()
	a.Hub.SetIdentity(account, "") // from here on they get nothing more
	// The groups go first. If it ends right here, the same owner only gets new ones.
	err := a.Hub.Store.ForgetGroups(ctx)
	if err == nil {
		err = a.Hub.Store.Set(ctx, settingOwner, "")
	}
	if err != nil {
		a.Hub.SetIdentity(account, owner)
		return err
	}
	a.Hub.SetBlocked(front.Blocked{})
	a.newPairCode()
	a.setFindable(ctx, true)
	return nil
}

var errNothingToSolve = i18n.Error("there is nothing to solve right now")

// solve clears whatever stops Signal from delivering messages.
func (a *App) solve(ctx context.Context, captcha string) error {
	account, owner := a.Hub.Identity()
	blocked := a.Hub.Blocked()
	var err error
	switch blocked.Kind {
	case "captcha":
		err = a.Hub.Signal.Call(ctx, "submitRateLimitChallenge", map[string]any{
			"account": account.ID(), "challenge": blocked.Token, "captcha": strings.TrimSpace(captcha),
		}, nil)
	case "identity":
		err = a.Hub.Signal.Call(ctx, "trust", map[string]any{
			"account": account.ID(), "recipient": owner, "trustAllKnownKeys": true,
		}, nil)
	default:
		return errNothingToSolve
	}
	if err == nil {
		a.Hub.SetBlocked(front.Blocked{})
	}
	return err
}

func (a *App) tell(ctx context.Context, text string) {
	if err := a.Hub.Tell(ctx, text); err != nil {
		a.Log.Err(err).Msg("Failed to message the owner")
	}
}

func (a *App) onStatus(n *network, state *status.BridgeState) {
	if state.StateEvent == "" || state.StateEvent == status.StateRunning {
		return
	}
	detail := state.Message
	if detail == "" {
		detail = string(state.Error)
	}
	a.mu.Lock()
	before := n.state
	n.state, n.detail = state.StateEvent, detail
	back := false
	switch state.StateEvent {
	case status.StateTransientDisconnect, status.StateUnknownError:
		if n.downSince.IsZero() {
			n.downSince = time.Now()
		}
	case status.StateConnected, status.StateBackfilling:
		back = n.warned
		n.downSince, n.warned = time.Time{}, false
	case status.StateBadCredentials, status.StateLoggedOut: // these have their own message
		n.downSince, n.warned = time.Time{}, false
	}
	a.mu.Unlock()
	if state.StateEvent == status.StateConnected && a.Hub.Away() {
		// The internet connection works again, so the bot's account can be back too.
		a.accountFound()
		a.findAccount()
	}
	if back {
		go a.tell(context.Background(), i18n.T("✅ %s is connected again.", DisplayNames[n.name]))
	}
	if state.StateEvent == status.StateBadCredentials && before != state.StateEvent {
		text := i18n.T("⚠️ %s has disconnected this bridge, so its messages no longer reach you. Connect it again in the control panel.", DisplayNames[n.name])
		if detail != "" {
			text += reason(detail)
		}
		go a.tell(context.Background(), text)
	}
}

// outagePatience is how long a network may be unreachable before the owner hears of
// it. Short gaps are normal, and the network hands over what was missed.
const outagePatience = 15 * time.Minute

// warnAboutOutages tells the owner about networks that stay unreachable, as missing
// messages look just like nobody writing.
func (a *App) warnAboutOutages(ctx context.Context, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, n := range a.networks {
		if n.warned || n.downSince.IsZero() || now.Sub(n.downSince) < outagePatience {
			continue
		}
		n.warned = true
		since := n.downSince
		text := i18n.T("⚠️ %s can't be reached since %s, so its messages don't arrive. I keep trying, and will tell you when it works again.",
			DisplayNames[n.name], since.Format("15:04"))
		go func() {
			// If Signal can't be reached either, it is the internet connection that is
			// down. Try again later instead of delivering old news.
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if err := a.Hub.Tell(ctx, text); err != nil {
				a.mu.Lock()
				defer a.mu.Unlock()
				if n.downSince.Equal(since) {
					n.warned = false
				}
			}
		}()
	}
}

func (a *App) user(ctx context.Context, n *network) (*bridgev2.User, error) {
	user, err := n.bridge.GetUserByMXID(ctx, front.OwnerMXID)
	if err == nil && user == nil {
		err = errors.New("owner not found")
	}
	return user, err
}

var errNotConnected = i18n.Error("not connected")

// errOff is for a network that isn't in the settings file.
func errOff(name string) error {
	return i18n.Errorf("%s is switched off. Turn it on in the control panel.", DisplayNames[name])
}

func (a *App) login(ctx context.Context, name string) (*bridgev2.UserLogin, error) {
	n := a.network(name)
	if n == nil {
		return nil, errOff(name)
	}
	if !a.isStarted() {
		return nil, front.ErrNotSetUp
	}
	user, err := a.user(ctx, n)
	if err != nil {
		return nil, err
	}
	login := user.GetDefaultLogin()
	if login == nil || login.Client == nil {
		return nil, i18n.Errorf("%s is %w", DisplayNames[name], errNotConnected)
	}
	return login, nil
}

func (a *App) isStarted() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.started
}

// sendAsOwner puts a message into a chat as if the owner had typed it.
func (a *App) sendAsOwner(ctx context.Context, room *front.Room, evtID id.EventID, text string) {
	conn := a.Hub.Connector(room.Network)
	conn.Deliver(ctx, &event.Event{
		ID: evtID, RoomID: room.ID, Sender: front.OwnerMXID, Type: event.EventMessage, Timestamp: time.Now().UnixMilli(),
		Content: event.Content{
			Parsed: &event.MessageEventContent{MsgType: event.MsgText, Body: text, Mentions: &event.Mentions{}},
			Raw:    map[string]any{},
		},
	})
}

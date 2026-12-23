package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"only-signal/internal/config"
	"only-signal/internal/front"
	"only-signal/internal/i18n"
	"only-signal/internal/signalcli"
)

//go:embed web/index.html
var page []byte

// The control panel can send messages as you, so it has a password, kept in a file
// only you can read. It changes every time the bridge starts: a password that got
// out, such as through an old browser tab, stops working at the next start.
const tokenFile = "panel-token"

// ReadPanelToken returns the password of the running bridge.
func ReadPanelToken(dataDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, tokenFile))
	if token := strings.TrimSpace(string(raw)); err == nil && len(token) >= 20 {
		return token, nil
	}
	return "", ErrNotRunning
}

// NewPanelToken makes a new password and saves it.
func NewPanelToken(dataDir string) (string, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	token := rand.Text()
	tmp, err := os.CreateTemp(dataDir, ".panel-token-*") // only readable by this user
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(token + "\n")
	if err = errors.Join(err, tmp.Close()); err != nil {
		return "", err
	}
	path := filepath.Join(dataDir, tokenFile)
	// Windows refuses to replace a file that "open" is reading right now.
	for range 50 {
		if err = os.Rename(tmp.Name(), path); err == nil {
			return token, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return "", err
}

// ErrNotRunning means no bridge answers, so the panel can't be opened.
var ErrNotRunning = i18n.Error("only-signal isn't running. Start it with: only-signal run")

// Proof shows that the server knows the password without sending it, so "open"
// never hands the password to some other program that took the port.
func Proof(token, challenge string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(challenge))
	return hex.EncodeToString(mac.Sum(nil))
}

// How long the link that "open" gives the browser works. It works only once, and the
// browser uses it up as soon as the page loads, so the link that other users can see
// in the list of running programs is normally worth nothing.
const launchCodeLife = 2 * time.Minute

// LaunchCode makes a one-time code that the panel page swaps for the password.
func (a *App) LaunchCode() string {
	code := rand.Text()
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for c, expires := range a.launchCodes {
		if now.After(expires) {
			delete(a.launchCodes, c)
		}
	}
	if len(a.launchCodes) < 100 {
		a.launchCodes[code] = now.Add(launchCodeLife)
	}
	return code
}

func (a *App) useLaunchCode(code string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	expires, ok := a.launchCodes[code]
	delete(a.launchCodes, code)
	return ok && time.Now().Before(expires)
}

// Listen opens the control panel's port, refusing anything but this computer.
func Listen(addr string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, i18n.Error("listen: only addresses on this computer are allowed, such as 127.0.0.1:8377")
	}
	return net.Listen("tcp", addr)
}

func (a *App) Handler(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(bytes.Replace(page, []byte(`lang="en"`), []byte(`lang="`+i18n.Language()+`"`), 1))
	})
	handle := func(pattern string, fn func(ctx context.Context, in map[string]string) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			given := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(given), []byte(token)) != 1 {
				reply(w, http.StatusUnauthorized, map[string]string{"error": i18n.T("Open the panel with: only-signal open")})
				return
			}
			ctx, in := r.Context(), map[string]string{}
			if r.Method == http.MethodPost {
				if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&in); err != nil {
					reply(w, http.StatusBadRequest, map[string]string{"error": i18n.T("unreadable request")})
					return
				}
				// An action goes on when the browser tab is closed. Stopping halfway could
				// leave an account that Signal knows about and the bridge doesn't.
				ctx = context.WithoutCancel(ctx)
			}
			if strings.HasPrefix(pattern, "POST /api/signal/") {
				a.mu.Lock()
				a.setupUsed = time.Now()
				a.mu.Unlock()
			}
			out, err := fn(a.Log.WithContext(ctx), in)
			if err != nil {
				reply(w, http.StatusUnprocessableEntity, map[string]string{"error": i18n.Library(err.Error())})
				return
			}
			if out == nil {
				out = map[string]bool{"ok": true}
			}
			reply(w, http.StatusOK, out)
		})
	}
	// The only two endpoints that work without the password.
	mux.HandleFunc("GET /api/proof", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, map[string]string{"proof": Proof(token, r.URL.Query().Get("challenge"))})
	})
	mux.HandleFunc("POST /api/session", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&in); err != nil || !a.useLaunchCode(in["code"]) {
			reply(w, http.StatusUnauthorized, map[string]string{"error": i18n.T("This link was already used. Open the panel again with: only-signal open")})
			return
		}
		reply(w, http.StatusOK, map[string]string{"token": token})
	})
	handle("POST /api/launch", func(context.Context, map[string]string) (any, error) {
		return map[string]string{"code": a.LaunchCode()}, nil
	})
	handle("GET /api/state", func(ctx context.Context, _ map[string]string) (any, error) { return a.state(ctx), nil })
	handle("POST /api/signal/link", func(ctx context.Context, _ map[string]string) (any, error) { return nil, a.linkSignal(ctx) })
	handle("POST /api/signal/register", func(ctx context.Context, in map[string]string) (any, error) {
		number, err := cleanNumber(in["number"])
		if err != nil {
			return nil, err
		}
		params := map[string]any{"account": number, "voice": in["voice"] == "true"}
		if captcha := strings.TrimSpace(in["captcha"]); captcha != "" {
			params["captcha"] = captcha
		}
		return nil, registerError(a.Hub.Signal.Call(ctx, "register", params, nil))
	})
	handle("POST /api/signal/verify", func(ctx context.Context, in map[string]string) (any, error) {
		number, err := cleanNumber(in["number"])
		if err != nil {
			return nil, err
		}
		code, err := cleanCode(in["code"])
		if err != nil {
			return nil, err
		}
		params := map[string]any{"account": number, "verificationCode": code}
		if pin := strings.TrimSpace(in["pin"]); pin != "" {
			params["pin"] = pin
		}
		if err := a.Hub.Signal.Call(ctx, "verify", params, nil); err != nil {
			return nil, registerError(err)
		}
		return nil, a.newAccount(ctx)
	})
	handle("POST /api/signal/unpair", func(ctx context.Context, _ map[string]string) (any, error) { return nil, a.unpair(ctx) })
	handle("POST /api/signal/solve", func(ctx context.Context, in map[string]string) (any, error) {
		return nil, a.solve(ctx, in["captcha"])
	})
	handle("POST /api/login/start", func(_ context.Context, in map[string]string) (any, error) {
		return nil, a.startLogin(in["network"], in["flow"])
	})
	handle("POST /api/login/submit", func(_ context.Context, in map[string]string) (any, error) {
		return nil, a.submitLogin(in["network"], in)
	})
	handle("POST /api/login/cancel", func(_ context.Context, in map[string]string) (any, error) {
		a.cancelLogin(in["network"])
		return nil, nil
	})
	handle("POST /api/logout", func(ctx context.Context, in map[string]string) (any, error) {
		return nil, a.logout(ctx, in["network"])
	})
	handle("POST /api/settings", func(ctx context.Context, in map[string]string) (any, error) {
		return a.switches(ctx, in["network"], true)
	})
	handle("POST /api/private", func(ctx context.Context, in map[string]string) (any, error) {
		return a.harden(ctx, in["network"])
	})
	handle("POST /api/networks/on", func(ctx context.Context, in map[string]string) (any, error) {
		return nil, a.turnOn(ctx, in["network"], in["api_id"], in["api_hash"])
	})
	handle("POST /api/language", func(_ context.Context, in map[string]string) (any, error) {
		return nil, a.setLanguage(in["language"])
	})
	handle("POST /api/keep", func(ctx context.Context, in map[string]string) (any, error) {
		return nil, a.setKeepDays(ctx, in["days"])
	})
	handle("POST /api/tell", func(ctx context.Context, in map[string]string) (any, error) {
		if !a.paired() {
			return nil, front.ErrNotSetUp
		}
		ctx, cancel := context.WithTimeout(ctx, TellLimit)
		defer cancel()
		return nil, a.Hub.Tell(ctx, in["text"])
	})
	handle("POST /api/tick", func(ctx context.Context, in map[string]string) (any, error) {
		return nil, a.tick(ctx, in["network"], in["item"], in["done"] == "true")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A website that points its own name at 127.0.0.1 still sends that name here.
		host, _, err := net.SplitHostPort(r.Host)
		if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// TellLimit is how long the "tell" command keeps trying.
const TellLimit = 30 * time.Second

type networkView struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Status      netStatus  `json:"status"`
	LoggedIn    bool       `json:"loggedIn"`
	Flows       []flowView `json:"flows"`
	Login       *loginView `json:"login"`
	SettingsURL string     `json:"settingsURL"`
	Checklist   []Item     `json:"checklist"`
	Automatic   bool       `json:"automatic"`
}

// offView is a network that can be turned on.
type offView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// State is everything the control panel shows.
type State struct {
	SignalError string        `json:"signalError,omitempty"`
	HasAccount  bool          `json:"hasAccount"`
	AccountAway bool          `json:"accountAway,omitempty"` // it can't be used right now
	Account     string        `json:"account"`
	Paired      bool          `json:"paired"`
	Blocked     string        `json:"blocked,omitempty"`
	PairCode    string        `json:"pairCode,omitempty"`
	LinkImage   string        `json:"linkImage,omitempty"`
	LinkError   string        `json:"linkError,omitempty"`
	Networks    []networkView `json:"networks"`
	Off         []offView     `json:"off"`
	Language    string        `json:"language"`
	KeepDays    int           `json:"keepDays"` // 0 is forever
}

func (a *App) state(ctx context.Context) State {
	account, _ := a.Hub.Identity()
	a.mu.Lock()
	linkURI, linkErr, code := a.linkURI, a.linkErr, a.pairCode
	a.mu.Unlock()
	st := State{HasAccount: account.ID() != "", AccountAway: a.Hub.Away(), Account: account.ID(), Paired: a.paired(), Blocked: a.Hub.Blocked().Kind, LinkError: linkErr, Language: i18n.Language(), KeepDays: a.keepDays()}
	if err := a.Signal.LastError(); err != nil {
		st.SignalError = err.Error()
	}
	if linkURI != "" {
		st.LinkImage, _ = qrImage(linkURI)
	}
	if st.HasAccount && !st.Paired {
		st.PairCode = code
	}
	on := a.switchedOn()
	for _, name := range config.AllNetworks {
		if !slices.Contains(on, name) {
			st.Off = append(st.Off, offView{name, DisplayNames[name]})
		}
	}
	for _, name := range on {
		_, err := a.login(ctx, name)
		st.Networks = append(st.Networks, networkView{
			ID: name, Name: DisplayNames[name], Status: a.networkStatus(ctx, name), LoggedIn: err == nil,
			Flows: a.flows(name), Login: a.loginView(name), SettingsURL: SettingsURL[name],
			Checklist: a.checklist(ctx, name), Automatic: name == "whatsapp",
		})
	}
	return st
}

// linkSignal adds this computer to the bot's Signal account. The QR code is
// returned through state; scanning it finishes in the background.
func (a *App) linkSignal(ctx context.Context) error {
	var res struct {
		URI string `json:"deviceLinkUri"`
	}
	if err := a.Hub.Signal.Call(ctx, "startLink", map[string]any{}, &res); err != nil {
		return err
	}
	if u, err := url.Parse(res.URI); err != nil || u.Scheme != "sgnl" {
		return i18n.Error("signal-cli returned an unexpected link")
	}
	a.mu.Lock()
	a.linkURI, a.linkErr = res.URI, ""
	a.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(a.Log.WithContext(context.Background()), 5*time.Minute)
		defer cancel()
		var acc signalcli.Account
		err := a.Hub.Signal.Call(ctx, "finishLink", map[string]any{"deviceLinkUri": res.URI, "deviceName": "only-signal"}, &acc)
		if err == nil {
			err = a.newAccount(ctx)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.linkURI == res.URI {
			a.linkURI = ""
			if err != nil {
				a.linkErr = err.Error()
			}
		}
	}()
	return nil
}

// newAccount names the bot so it is recognisable in your chat list.
func (a *App) newAccount(ctx context.Context) error {
	if err := a.refreshIdentity(ctx); err != nil {
		return err
	}
	account, _ := a.Hub.Identity()
	err := a.Hub.Signal.Call(ctx, "updateProfile", map[string]any{"account": account.ID(), "givenName": "Only Signal"}, nil)
	if err != nil {
		a.Log.Warn().Err(err).Msg("Could not set the bot's name")
	}
	a.wake() // if its owner is known already, the networks can start
	return nil
}

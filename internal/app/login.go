package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/skip2/go-qrcode"
	discord "go.mau.fi/mautrix-discord/pkg/connector"
	telegram "go.mau.fi/mautrix-telegram/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/status"

	"only-signal/internal/i18n"
)

// loginSession walks one network's login steps for the control panel.
type loginSession struct {
	mu      sync.Mutex
	process bridgev2.LoginProcess
	step    *bridgev2.LoginStep
	err     error
	busy    bool
	cancel  context.CancelFunc
	ctx     context.Context
}

type loginField struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Secret      bool     `json:"secret,omitempty"`
	Optional    bool     `json:"optional,omitempty"`
	Options     []option `json:"options,omitempty"`
}

type option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// loginView is what the control panel draws.
type loginView struct {
	State        string       `json:"state"` // form, cookies, qr, code, wait, done, error
	Instructions string       `json:"instructions,omitempty"`
	Fields       []loginField `json:"fields,omitempty"`
	URL          string       `json:"url,omitempty"`
	Image        string       `json:"image,omitempty"`
	Code         string       `json:"code,omitempty"`
	Error        string       `json:"error,omitempty"`
}

type flowView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (a *App) flows(name string) []flowView {
	n := a.network(name)
	if n == nil {
		return nil
	}
	var out []flowView
	for _, f := range n.bridge.Network.GetLoginFlows() {
		// Skip flows that need a special browser, and bot accounts, which can't see your chats.
		if len(f.RequiredClientCapabilities) > 0 || f.ID == "bot" {
			continue
		}
		// Discord's other two need a captcha or a script run inside its page.
		if name == "discord" && f.ID != discord.LoginFlowIDRemoteAuth && f.ID != discord.LoginFlowIDToken {
			continue
		}
		// For developers: it takes over a session from somewhere else.
		if name == "telegram" && f.ID == telegram.LoginFlowIDManual {
			continue
		}
		out = append(out, flowView{f.ID, i18n.Message(f.Name), i18n.Message(f.Description)})
	}
	return out
}

func qrImage(data string) (string, error) {
	png, err := qrcode.Encode(data, qrcode.Medium, 320)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}

// loginLimit is how long connecting a network may take.
const loginLimit = 15 * time.Minute

func (a *App) startLogin(name, flow string) error {
	n := a.network(name)
	if n == nil {
		return errOff(name)
	}
	if !a.isStarted() {
		return i18n.Error("finish the Signal steps first")
	}
	ctx, cancel := context.WithTimeout(a.Log.WithContext(context.Background()), loginLimit)
	user, err := a.user(ctx, n)
	if err != nil {
		cancel()
		return err
	}
	if len(user.GetUserLogins()) == 0 { // connecting again has to catch up instead
		a.connectedNow(ctx, name)
	}
	process, err := n.bridge.Network.CreateLogin(ctx, user, flow)
	if err != nil {
		cancel()
		return err
	}
	s := &loginSession{process: process, ctx: ctx, cancel: cancel}
	a.mu.Lock()
	old := a.logins[name]
	a.logins[name] = s
	a.mu.Unlock()
	if old != nil {
		old.stop()
	}
	var existing *bridgev2.UserLogin
	if len(user.GetUserLogins()) > 0 {
		existing = user.GetDefaultLogin()
	}
	s.advance(func(ctx context.Context) (*bridgev2.LoginStep, error) {
		if p, ok := process.(bridgev2.LoginProcessWithParams); ok {
			return p.StartWithParams(ctx, bridgev2.LoginStartParams{Override: existing})
		} else if p, ok := process.(bridgev2.LoginProcessWithOverride); ok && existing != nil {
			return p.StartWithOverride(ctx, existing)
		}
		return process.Start(ctx)
	})
	return nil
}

func (s *loginSession) stop() {
	s.mu.Lock()
	finished := s.err != nil || s.step != nil && s.step.Type == bridgev2.LoginStepTypeComplete
	s.mu.Unlock()
	s.cancel()
	if !finished {
		s.process.Cancel()
	}
}

// advance runs one step in the background. A QR code or pairing code is followed
// straight away by waiting for the other side.
func (s *loginSession) advance(run func(context.Context) (*bridgev2.LoginStep, error)) {
	s.mu.Lock()
	s.busy = true
	s.mu.Unlock()
	go func() {
		for {
			step, err := run(s.ctx)
			if err == nil && step == nil {
				err = i18n.Error("the login stopped without a reason")
			} else if err != nil && errors.Is(s.ctx.Err(), context.DeadlineExceeded) {
				err = i18n.Errorf("this took longer than %.0f minutes, so it was stopped. Start again", loginLimit.Minutes())
			}
			s.mu.Lock()
			s.busy, s.err = false, err
			if err == nil {
				s.step = step
			}
			s.mu.Unlock()
			if err != nil || step.Type != bridgev2.LoginStepTypeDisplayAndWait {
				return
			}
			waiter, ok := s.process.(bridgev2.LoginProcessDisplayAndWait)
			if !ok {
				return
			}
			run = waiter.Wait
		}
	}()
}

func (s *loginSession) view() loginView {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return loginView{State: "error", Error: i18n.Library(s.err.Error())}
	}
	if s.step == nil || s.busy {
		return loginView{State: "wait"}
	}
	v := loginView{Instructions: i18n.Message(s.step.Instructions)}
	switch s.step.Type {
	case bridgev2.LoginStepTypeUserInput:
		v.State = "form"
		for _, f := range s.step.UserInputParams.Fields {
			field := loginField{ID: f.ID, Name: i18n.Message(f.Name), Description: i18n.Message(f.Description), Optional: f.Optional}
			field.Secret = f.Type == bridgev2.LoginInputFieldTypePassword
			for _, o := range f.Options {
				field.Options = append(field.Options, option{o.Value, i18n.Message(o.Label)})
			}
			v.Fields = append(v.Fields, field)
		}
	case bridgev2.LoginStepTypeCookies:
		if len(s.step.CookiesParams.Fields) == 1 && s.step.CookiesParams.Fields[0].ID == discord.CaptchaExtractionField {
			return loginView{State: "error", Error: i18n.T("Discord wants a captcha, which can't be shown here. Wait a while, or connect with a token instead.")}
		}
		v.State, v.URL = "cookies", s.step.CookiesParams.URL
		for _, f := range s.step.CookiesParams.Fields {
			v.Fields = append(v.Fields, loginField{ID: f.ID, Name: f.ID, Optional: !f.Required, Secret: true})
		}
	case bridgev2.LoginStepTypeDisplayAndWait:
		d := s.step.DisplayAndWaitParams
		switch d.Type {
		case bridgev2.LoginDisplayTypeQR:
			img, err := qrImage(d.Data)
			if err != nil {
				return loginView{State: "error", Error: err.Error()}
			}
			v.State, v.Image = "qr", img
		case bridgev2.LoginDisplayTypeCode, bridgev2.LoginDisplayTypeEmoji:
			v.State, v.Code = "code", d.Data
		default:
			v.State = "wait"
		}
	case bridgev2.LoginStepTypeComplete:
		v.State = "done"
	default:
		return loginView{State: "error", Error: i18n.T("This way of logging in needs a browser feature the panel doesn't have. Choose another one.")}
	}
	return v
}

type exportedCookie struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// cookieExport reads the JSON that browser extensions export: a list of cookies, by
// itself or inside an object. It returns nil for anything else.
func cookieExport(pasted string) []exportedCookie {
	raw := []byte(strings.TrimSpace(pasted))
	var list []exportedCookie
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var framed struct {
		Cookies []exportedCookie `json:"cookies"`
	}
	if json.Unmarshal(raw, &framed) == nil {
		return framed.Cookies
	}
	return nil
}

// cookiePattern finds name=value pairs in whatever was pasted: a Cookie header,
// a "Copy as cURL" command, or lines copied from the browser's storage view.
var cookiePattern = regexp.MustCompile(`([A-Za-z0-9_.-]+)(?:=|"?\s*:\s*"|\t)([^;\s"']+)`)

func parseCookies(pasted string, wanted []loginField) map[string]string {
	found := map[string]string{}
	if list := cookieExport(pasted); list != nil {
		for _, c := range list {
			for _, f := range wanted {
				if f.ID == c.Name && found[f.ID] == "" && c.Value != "" {
					found[f.ID] = c.Value
				}
			}
		}
		return found
	}
	for _, match := range cookiePattern.FindAllStringSubmatch(pasted, -1) {
		for _, f := range wanted {
			if f.ID == match[1] && found[f.ID] == "" {
				found[f.ID] = match[2]
			}
		}
	}
	return found
}

func (a *App) submitLogin(name string, input map[string]string) error {
	a.mu.Lock()
	s := a.logins[name]
	a.mu.Unlock()
	if s == nil {
		return i18n.Error("start the login again")
	}
	view := s.view()
	switch view.State {
	case "cookies":
		p, ok := s.process.(bridgev2.LoginProcessCookies)
		if !ok {
			return i18n.Error("this login doesn't take cookies")
		}
		cookies := parseCookies(input["pasted"], view.Fields)
		for _, f := range view.Fields {
			if !f.Optional && cookies[f.ID] == "" {
				return i18n.Errorf("missing cookie: %s", f.ID)
			}
		}
		s.advance(func(ctx context.Context) (*bridgev2.LoginStep, error) { return p.SubmitCookies(ctx, cookies) })
	case "form":
		p, ok := s.process.(bridgev2.LoginProcessUserInput)
		if !ok {
			return i18n.Error("this login doesn't take input")
		}
		clean := map[string]string{}
		s.mu.Lock()
		fields := s.step.UserInputParams.Fields
		s.mu.Unlock()
		for _, f := range fields {
			f.FillDefaultValidate()
			val, err := f.Validate(input[f.ID])
			if err != nil {
				return errors.New(i18n.Message(f.Name) + ": " + i18n.Library(err.Error()))
			}
			clean[f.ID] = val
		}
		s.advance(func(ctx context.Context) (*bridgev2.LoginStep, error) { return p.SubmitUserInput(ctx, clean) })
	default:
		return i18n.Error("nothing to submit right now")
	}
	return nil
}

func (a *App) loginView(name string) *loginView {
	a.mu.Lock()
	s := a.logins[name]
	a.mu.Unlock()
	if s == nil {
		return nil
	}
	v := s.view()
	return &v
}

func (a *App) cancelLogin(name string) {
	a.mu.Lock()
	s := a.logins[name]
	delete(a.logins, name)
	a.mu.Unlock()
	if s != nil {
		s.stop()
	}
}

func (a *App) logout(ctx context.Context, name string) error {
	n := a.network(name)
	if n == nil || !a.isStarted() {
		return errNotConnected
	}
	user, err := a.user(ctx, n)
	if err != nil {
		return err
	}
	for _, login := range user.GetUserLogins() {
		login.Logout(ctx)
	}
	a.mu.Lock()
	n.state, n.detail = status.StateLoggedOut, ""
	n.downSince, n.warned = time.Time{}, false
	a.mu.Unlock()
	a.cancelLogin(name)
	return nil
}

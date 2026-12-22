package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/types"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/event"

	"only-signal/internal/config"
	"only-signal/internal/signalcli"
)

type rig struct {
	*testing.T
	name   string // the network the fake one stands in for
	app    *App
	signal *fakeSignal
	net    *fakeNetwork
	clock  int64
}

func newRig(t *testing.T) *rig { return newRigOn(t, "whatsapp") }

func newRigOn(t *testing.T, name string) *rig {
	settings := "networks: [" + name + "]"
	if name == "telegram" {
		settings += "\ntelegram_api_id: 1\ntelegram_api_hash: made up"
	}
	cfg, err := config.Parse([]byte(settings))
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	// Not the test writer: the engine may still be logging just after a test ends.
	a, err := New(cfg, zerolog.New(os.Stderr).Level(zerolog.WarnLevel))
	if err != nil {
		t.Fatal(err)
	}
	a.notice = func(string, string) {}
	r := &rig{T: t, name: name, app: a, signal: &fakeSignal{calls: make(chan fakeCall, 256), ts: time.Now().UnixMilli()}, net: &fakeNetwork{seen: make(chan string, 64)}, clock: 500000}
	a.Hub.Signal = r.signal
	ctx := context.Background()
	if err = a.addNetwork(ctx, name, r.net, nil); err != nil {
		t.Fatal(err)
	}
	if err = a.refreshIdentity(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.stopNetworks(); a.Hub.Store.Close() })
	return r
}

func (r *rig) from(uuid, group string, msg signalcli.DataMessage) int64 {
	r.clock++
	msg.Timestamp = r.clock
	if group != "" {
		msg.GroupInfo = &struct {
			GroupID string `json:"groupId"`
			Type    string `json:"type"`
		}{GroupID: group}
	}
	r.app.Hub.HandleEnvelope("+100", &signalcli.Envelope{SourceUUID: uuid, Timestamp: r.clock, DataMessage: &msg})
	return r.clock
}

func (r *rig) expect(want string) {
	r.Helper()
	select {
	case got := <-r.net.seen:
		if got != want {
			r.Fatalf("network got %q, want %q", got, want)
		}
	case <-time.After(10 * time.Second):
		r.Fatalf("network never got %q", want)
	}
}

func (r *rig) quiet() {
	r.Helper()
	select {
	case got := <-r.net.seen:
		r.Fatalf("network unexpectedly got %q", got)
	case call := <-r.signal.calls:
		r.Fatalf("Signal unexpectedly asked to %s %v", call.Method, call.Params)
	case <-time.After(300 * time.Millisecond):
	}
}

func (r *rig) waitLogin(state string) {
	r.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		v := r.app.loginView(r.name)
		if v.State == state {
			return
		} else if v.State == "error" {
			r.Fatal(v.Error)
		}
	}
	r.Fatalf("login never reached %q", state)
}

// connect pairs the owner and logs in to the fake network.
func (r *rig) connect() {
	r.Helper()
	r.from("owner", "", signalcli.DataMessage{Message: strings.ToLower(r.app.pairCode)})
	r.signal.next(r.T, "send")
	r.app.startNetworks(context.Background())
	if err := r.app.startLogin(r.name, "cookies"); err != nil {
		r.Fatal(err)
	}
	r.waitLogin("cookies")
	err := r.app.submitLogin(r.name, map[string]string{"pasted": "Cookie: datr=x; c_user=42; xs=secret%3A1; other=2"})
	if err != nil {
		r.Fatal(err)
	}
	r.waitLogin("done")
}

func (r *rig) remote(chat string, id networkid.MessageID, kind bridgev2.RemoteEventType, target networkid.MessageID, part func(bridgev2.MatrixAPI) *event.MessageEventContent) {
	r.Helper()
	r.remoteAt(time.Now(), chat, id, kind, target, part)
}

func (r *rig) login() *bridgev2.UserLogin {
	r.Helper()
	login, err := r.app.login(context.Background(), r.name)
	if err != nil {
		r.Fatal(err)
	}
	return login
}

// remoteAt is for something that was written earlier than it arrives.
func (r *rig) remoteAt(at time.Time, chat string, id networkid.MessageID, kind bridgev2.RemoteEventType, target networkid.MessageID, part func(bridgev2.MatrixAPI) *event.MessageEventContent) {
	r.Helper()
	r.net.br.QueueRemoteEvent(r.login(), &simplevent.Message[any]{
		EventMeta: simplevent.EventMeta{Type: kind, PortalKey: networkid.PortalKey{ID: networkid.PortalID(chat), Receiver: "me"},
			Sender: bridgev2.EventSender{Sender: "anna"}, CreatePortal: true, Timestamp: at},
		ID: id, TargetMessage: target,
		ConvertMessageFunc: func(_ context.Context, _ *bridgev2.Portal, intent bridgev2.MatrixAPI, _ any) (*bridgev2.ConvertedMessage, error) {
			return &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{{Type: event.EventMessage, Content: part(intent)}}}, nil
		},
		ConvertEditFunc: func(_ context.Context, _ *bridgev2.Portal, intent bridgev2.MatrixAPI, existing []*database.Message, _ any) (*bridgev2.ConvertedEdit, error) {
			return &bridgev2.ConvertedEdit{ModifiedParts: []*bridgev2.ConvertedEditPart{{Part: existing[0], Type: event.EventMessage, Content: part(intent)}}}, nil
		},
	})
}

func text(body string) func(bridgev2.MatrixAPI) *event.MessageEventContent {
	return func(bridgev2.MatrixAPI) *event.MessageEventContent {
		return &event.MessageEventContent{MsgType: event.MsgText, Body: body}
	}
}

func TestConversation(t *testing.T) {
	r := newRig(t)
	r.connect()

	// The first message creates a private group and arrives without a name prefix.
	r.remote("anna", "m1", bridgev2.RemoteEventMessage, "", text("hello"))
	group := r.signal.next(t, "updateGroup").Params
	if group["name"] != "Anna · WA" || group["setPermissionAddMember"] != "only-admins" || group["members"].([]any)[0] != "owner" {
		t.Fatalf("group: %v", group)
	}
	first := r.signal.next(t, "send")
	if first.Params["message"] != "hello" || first.Params["groupId"] != "group-1" {
		t.Fatalf("send: %v", first.Params)
	}

	// Replying, reacting, editing and deleting all reach the right message.
	mine := r.from("owner", "group-1", signalcli.DataMessage{Message: "hi", Quote: &signalcli.Quote{ID: first.TS, AuthorUUID: "bot-aci"}})
	r.expect("m.text:hi reply=m1")
	react := signalcli.Reaction{Emoji: "👍", TargetAuthorUUID: "bot-aci", TargetSentTimestamp: first.TS}
	r.from("owner", "group-1", signalcli.DataMessage{Reaction: &react})
	r.expect("react m1 👍")
	react.IsRemove = true
	r.from("owner", "group-1", signalcli.DataMessage{Reaction: &react})
	r.expect("unreact m1")

	edit := func(target int64, body string) int64 {
		r.clock++
		data := &signalcli.DataMessage{Timestamp: r.clock, Message: body}
		data.GroupInfo = &struct {
			GroupID string `json:"groupId"`
			Type    string `json:"type"`
		}{GroupID: "group-1"}
		r.app.Hub.HandleEnvelope("+100", &signalcli.Envelope{SourceUUID: "owner", EditMessage: &signalcli.EditMessage{TargetSentTimestamp: target, DataMessage: data}})
		return r.clock
	}
	second := edit(mine, "hi!")
	r.expect("edit mine-hi:hi!")
	edit(second, "hi!!") // Signal refers to the previous edit here, not the original
	r.expect("edit mine-hi:hi!!")

	// Their edit changes the same Signal message.
	r.remote("anna", "m1", bridgev2.RemoteEventEdit, "m1", text("hello there"))
	if p := r.signal.next(t, "send").Params; p["message"] != "hello there" || p["editTimestamp"] != float64(first.TS) {
		t.Fatalf("edit: %v", p)
	}

	del := signalcli.DataMessage{RemoteDelete: &struct {
		TargetTimestamp int64 `json:"targetTimestamp"`
		Timestamp       int64 `json:"timestamp"`
	}{TargetTimestamp: mine}}
	r.from("owner", "group-1", del)
	r.expect("delete mine-hi")

	// Failures are reported, not swallowed.
	r.from("owner", "group-1", signalcli.DataMessage{Message: "please fail"})
	r.expectWarning("Not delivered: server said no\n> please fail")
}

// expectWarning checks that the bridge warned in the owner's direct chat, where no
// contact can write, and never inside the chat's group.
func (r *rig) expectWarning(want string) {
	r.Helper()
	p := r.signal.next(r.T, "send").Params
	msg, _ := p["message"].(string)
	recipients, _ := p["recipient"].([]any)
	if p["groupId"] != nil || len(recipients) != 1 || recipients[0] != "owner" || !strings.HasPrefix(msg, "⚠️ ") || !strings.Contains(msg, want) {
		r.Fatalf("warning: %v, want %q in the direct chat", p, want)
	}
}

func TestGroupsShowWhoIsTalking(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.remote("family", "g1", bridgev2.RemoteEventMessage, "", text("dinner?"))
	p := r.signal.next(t, "send").Params
	if p["message"] != "Anna\ndinner?" || p["textStyles"].([]any)[0] != "0:4:BOLD" {
		t.Fatalf("send: %v", p)
	}
}

func TestFilesBothWays(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.remote("anna", "m1", bridgev2.RemoteEventMessage, "", func(intent bridgev2.MatrixAPI) *event.MessageEventContent {
		uri, _, err := intent.UploadMedia(context.Background(), "!x:signal", []byte("jpeg"), "../../evil\n.jpg", "image/jpeg")
		if err != nil {
			t.Error(err)
		}
		return &event.MessageEventContent{MsgType: event.MsgImage, URL: uri, Body: "look", FileName: "a.jpg"}
	})
	p := r.signal.next(t, "send").Params
	path := p["attachments"].([]any)[0].(string)
	if p["message"] != "look" || !strings.HasPrefix(path, r.app.Config.DataDir) || filepath.Clean(path) != path {
		t.Fatalf("send: %v", p)
	}

	dir := filepath.Join(r.app.Config.DataDir, "signal", "attachments")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "abc.jpg"), []byte("photo"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "see this", Attachments: []signalcli.Attachment{{ID: "abc.jpg", ContentType: "image/jpeg"}}})
	r.expect("m.image:see this data=photo")
}

func TestOnlyTheOwnerIsHeard(t *testing.T) {
	r := newRig(t)
	// A stranger's guesses must not change the code the owner sees.
	code := r.app.pairCode
	for range 20 {
		r.from("stranger", "", signalcli.DataMessage{Message: "AAAAAAAA"})
	}
	if r.app.pairCode != code || r.app.paired() {
		t.Fatal("a stranger changed the pairing code")
	}
	// After too many wrong guesses even the right code is refused from them.
	r.from("stranger", "", signalcli.DataMessage{Message: code})
	if r.app.paired() {
		t.Fatal("a stranger could keep guessing")
	}
	r.connect() // the owner pairs with the code still on the screen
	r.remote("anna", "m1", bridgev2.RemoteEventMessage, "", text("hello"))
	r.signal.next(t, "send")
	r.from("stranger", "group-1", signalcli.DataMessage{Message: "let me in"})
	r.from("stranger", "", signalcli.DataMessage{Message: "status"})
	r.from("stranger", "", signalcli.DataMessage{Message: r.app.pairCode})
	r.quiet()
	if _, owner := r.app.Hub.Identity(); owner != "owner" {
		t.Fatalf("owner is %q", owner)
	}
}

func TestCallLink(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.remote("anna", "c1", bridgev2.RemoteEventMessage, "", func(bridgev2.MatrixAPI) *event.MessageEventContent {
		return &event.MessageEventContent{MsgType: event.MsgText, Body: "Incoming call.", BeeperActionMessage: &event.BeeperActionMessage{Type: event.BeeperActionMessageCall}}
	})
	if msg := r.signal.next(t, "send").Params["message"].(string); !strings.Contains(msg, "/call") {
		t.Fatalf("call notice: %q", msg)
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/call"})
	mine := r.signal.next(t, "send").Params["message"].(string)
	link := mine[strings.Index(mine, "https://"):]
	theirs := <-r.net.seen
	if !strings.HasSuffix(theirs, link) || len(link) < len("https://meet.jit.si/only-signal-")+20 {
		t.Fatalf("links differ: %q and %q", mine, theirs)
	}
}

func TestControlMessages(t *testing.T) {
	r := newRig(t)
	r.connect()
	for in, want := range map[string]string{
		"status": "WhatsApp: connected", "chat": "Which network?", "chat xx anna": "I don't know",
		"hello": "Send these to me", "private ig": "only lets you change these yourself", "call wa": "Who?",
	} {
		if got := r.app.control(context.Background(), in); !strings.Contains(got, want) {
			t.Errorf("%q answered %q, want %q", in, got, want)
		}
	}
}

func TestRestartKeepsChats(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.remote("anna", "m1", bridgev2.RemoteEventMessage, "", text("hello"))
	r.signal.next(t, "send")
	r.app.stopNetworks()
	r.app.Hub.Store.Close()

	a, err := New(r.app.Config, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	r.app, a.Hub.Signal = a, r.signal
	ctx := context.Background()
	if err = a.addNetwork(ctx, "whatsapp", r.net, nil); err != nil {
		t.Fatal(err)
	}
	if err = a.refreshIdentity(ctx); err != nil {
		t.Fatal(err)
	}
	a.startNetworks(ctx)
	t.Cleanup(func() { a.stopNetworks(); a.Hub.Store.Close() })
	r.from("owner", "group-1", signalcli.DataMessage{Message: "still here"})
	r.expect("m.text:still here")
}

func TestPanelAccess(t *testing.T) {
	r := newRig(t)
	h := r.app.Handler("secret")
	for _, c := range []struct {
		host, auth string
		want       int
	}{
		{"127.0.0.1:8377", "Bearer secret", http.StatusOK},
		{"127.0.0.1:8377", "Bearer wrong", http.StatusUnauthorized},
		{"127.0.0.1:8377", "", http.StatusUnauthorized},
		{"evil.example:8377", "Bearer secret", http.StatusForbidden},
	} {
		req := httptest.NewRequest("GET", "/api/state", nil)
		req.Host = c.host
		req.Header.Set("Authorization", c.auth)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != c.want {
			t.Errorf("host %s auth %q: got %d, want %d", c.host, c.auth, w.Code, c.want)
		}
	}
	for addr, ok := range map[string]bool{"127.0.0.1:0": true, "0.0.0.0:0": false, "example.com:80": false} {
		l, err := Listen(addr)
		if (err == nil) != ok {
			t.Errorf("Listen(%s): %v", addr, err)
		}
		if l != nil {
			l.Close()
		}
	}
}

func TestWhatsAppSwitches(t *testing.T) {
	open := types.PrivacySettings{LastSeen: "all", Online: "all", Profile: "contacts", Status: "all", ReadReceipts: "all", GroupAdd: "all", CallAdd: "all"}
	closed := types.PrivacySettings{LastSeen: "none", Online: "match_last_seen", Profile: "none", Status: "none", ReadReceipts: "none", GroupAdd: "none", CallAdd: "known"}
	for _, s := range whatsappSwitches(open) {
		if s.Private {
			t.Errorf("%s: %s must not count as private", s.Name, s.Now)
		}
	}
	for _, s := range whatsappSwitches(closed) {
		if !s.Private {
			t.Errorf("%s: %s must count as private", s.Name, s.Now)
		}
	}
}

// "Same as last seen" is only as private as last seen is.
func TestOnlineFollowsLastSeen(t *testing.T) {
	for lastSeen, want := range map[types.PrivacySetting]Switch{
		"all": {"Online", "everyone", false}, "contacts": {"Online", "contacts", false}, "none": {"Online", "nobody", true},
	} {
		got := whatsappSwitches(types.PrivacySettings{LastSeen: lastSeen, Online: "match_last_seen"})[1]
		if got != want {
			t.Errorf("last seen by %s: %+v, want %+v", lastSeen, got, want)
		}
	}
}

// Every real connector must accept the settings we give it.
func TestRealConnectorsLoad(t *testing.T) {
	cfg, err := config.Parse([]byte("networks: [whatsapp, messenger, instagram, telegram, discord]\ndiscord_servers: [\"123\"]\ntelegram_api_id: 1\ntelegram_api_hash: x"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	a, err := New(cfg, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Hub.Store.Close()
	for _, name := range cfg.Networks {
		conn, overrides := a.connectorFor(name)
		if err := a.addNetwork(context.Background(), name, conn, overrides); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := a.network(name).bridge.StartConnectors(context.Background()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		flows := a.flows(name)
		if len(flows) == 0 {
			t.Errorf("%s has no usable login", name)
		}
		for _, flow := range flows {
			if name == "telegram" && flow.ID != "phone" && flow.ID != "qr" {
				t.Errorf("Telegram offers %q", flow.Name)
			}
		}
		a.network(name).bridge.StopWithTimeout(time.Second)
	}
}

func (r *rig) setErrs(errs ...error) {
	r.signal.mu.Lock()
	defer r.signal.mu.Unlock()
	r.signal.errs = errs
}

// firstMessage opens the chat with Anna and returns the Signal timestamp.
func (r *rig) firstMessage() int64 {
	r.Helper()
	r.remote("anna", "m1", bridgev2.RemoteEventMessage, "", text("hello"))
	return r.signal.next(r.T, "send").TS
}

func TestDeletingSeveralPhotosDeletesAll(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	dir := filepath.Join(r.app.Config.DataDir, "signal", "attachments")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var atts []signalcli.Attachment
	for _, name := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		atts = append(atts, signalcli.Attachment{ID: name, ContentType: "image/jpeg"})
	}
	sent := r.from("owner", "group-1", signalcli.DataMessage{Attachments: atts})
	for _, name := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		r.expect("m.image:" + name + " data=" + name)
	}
	r.from("owner", "group-1", signalcli.DataMessage{RemoteDelete: &struct {
		TargetTimestamp int64 `json:"targetTimestamp"`
		Timestamp       int64 `json:"timestamp"`
	}{TargetTimestamp: sent}})
	for _, name := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		r.expect("delete mine-" + name)
	}
}

func TestNothingVanishesSilently(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	for _, msg := range []signalcli.DataMessage{
		{Sticker: &struct{}{}}, {PollCreate: &struct{}{}}, {Contacts: []signalcli.Contact{{}}},
		{ViewOnce: true, Attachments: []signalcli.Attachment{{ID: "x.jpg", ContentType: "image/jpeg"}}},
	} {
		r.from("owner", "group-1", msg)
		r.expectWarning("Not delivered: ")
	}
	r.quiet()
}

func TestLeavingTheSignalGroupMakesANewOne(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.signal.mu.Lock()
	r.signal.left = map[string]bool{"group-1": true}
	r.signal.mu.Unlock()
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("are you there?"))
	r.signal.next(t, "send")
	r.signal.next(t, "updateGroup")
	if p := r.signal.next(t, "send").Params; p["groupId"] != "group-2" || p["message"] != "are you there?" {
		t.Fatalf("send: %v", p)
	}
	r.from("owner", "group-2", signalcli.DataMessage{Message: "yes"})
	r.expect("m.text:yes")
}

func TestSignalTroubleDelaysMessages(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.setErrs(
		&signalcli.RPCError{Code: -1, Message: "Failed to send message", Data: []byte(`{"response":{"timestamp":1,"results":[{"type":"NETWORK_FAILURE"}]}}`)},
		signalcli.ErrInterrupted,
		&signalcli.RPCError{Code: -5, Message: "slow down", Data: []byte(`{"response":{"timestamp":1,"results":[{"type":"RATE_LIMIT_FAILURE","token":"tok"}]}}`)},
	)
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("again"))
	for deadline := time.Now().Add(10 * time.Second); r.app.Hub.Blocked().Kind != "captcha"; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the captcha was not noticed")
		}
	}
	if err := r.app.solve(context.Background(), " signalcaptcha://x "); err != nil {
		t.Fatal(err)
	}
	if p := r.signal.next(t, "submitRateLimitChallenge").Params; p["challenge"] != "tok" || p["captcha"] != "signalcaptcha://x" {
		t.Fatalf("challenge: %v", p)
	}
	if p := r.signal.next(t, "send").Params; p["message"] != "again" {
		t.Fatalf("send: %v", p)
	}
}

func (r *rig) theyReact(sender networkid.UserID, kind bridgev2.RemoteEventType) {
	r.Helper()
	login, err := r.app.login(context.Background(), "whatsapp")
	if err != nil {
		r.Fatal(err)
	}
	r.net.br.QueueRemoteEvent(login, &simplevent.Reaction{
		EventMeta: simplevent.EventMeta{Type: kind, PortalKey: networkid.PortalKey{ID: "family", Receiver: "me"},
			Sender: bridgev2.EventSender{Sender: sender}, Timestamp: time.Now()},
		TargetMessage: "g1", Emoji: "👍",
	})
}

func TestTwoPeopleReactTheSame(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.remote("family", "g1", bridgev2.RemoteEventMessage, "", text("dinner?"))
	r.signal.next(t, "send")
	for _, step := range []struct {
		who    networkid.UserID
		kind   bridgev2.RemoteEventType
		remove bool
	}{
		{"anna", bridgev2.RemoteEventReaction, false}, {"ben", bridgev2.RemoteEventReaction, false},
		{"anna", bridgev2.RemoteEventReactionRemove, false}, // Ben's is still there
		{"ben", bridgev2.RemoteEventReactionRemove, true},
	} {
		r.theyReact(step.who, step.kind)
		if p := r.signal.next(t, "sendReaction").Params; p["emoji"] != "👍" || p["remove"] != step.remove {
			t.Fatalf("%s: %v", step.who, p)
		}
	}
}

func TestChangingYourReactionRemovesTheOldOne(t *testing.T) {
	r := newRig(t)
	r.connect()
	ts := r.firstMessage()
	for _, emoji := range []string{"👍", "❤️"} {
		r.from("owner", "group-1", signalcli.DataMessage{Reaction: &signalcli.Reaction{Emoji: emoji, TargetAuthorUUID: "bot-aci", TargetSentTimestamp: ts}})
	}
	r.expect("react m1 👍")
	r.expect("unreact m1")
	r.expect("react m1 ❤️")
}

func TestLinkPreviewIsNotAnEdit(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.remote("anna", "m1", bridgev2.RemoteEventEdit, "m1", text("hello"))
	r.quiet()
}

func TestPairingHidesTheNumberOnlyAfterwards(t *testing.T) {
	r := newRig(t)
	for len(r.signal.calls) > 0 {
		if call := <-r.signal.calls; call.Method == "updateAccount" {
			t.Fatal("the bot must be findable until it is paired")
		}
	}
	r.from("owner", "", signalcli.DataMessage{Message: r.app.pairCode})
	if p := r.signal.next(t, "updateAccount").Params; p["discoverableByNumber"] != false {
		t.Fatalf("updateAccount: %v", p)
	}
}

func TestNewOwnerGetsNewGroups(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	if err := r.app.unpair(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "still me?"})
	r.from("second", "", signalcli.DataMessage{Message: r.app.pairCode})
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("hello again"))
	if p := r.signal.next(t, "updateGroup").Params; p["members"].([]any)[0] != "second" {
		t.Fatalf("group: %v", p)
	}
	select {
	case got := <-r.net.seen:
		t.Fatalf("the old owner was heard: %q", got)
	default:
	}
}

// signal-cli hands over waiting messages the moment it starts.
func TestMessagesFromBeforeTheStartAreKept(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.app.stopNetworks()
	r.app.Hub.Store.Close()

	a, err := New(r.app.Config, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	a.Config.Networks = nil // Run would add the real WhatsApp
	a.Config.SignalCLI = "/nonexistent"
	a.Signal.Command = []string{"/nonexistent"}
	r.app, a.Hub.Signal = a, r.signal
	ctx, cancel := context.WithCancel(context.Background())
	if err = a.addNetwork(ctx, "whatsapp", r.net, nil); err != nil {
		t.Fatal(err)
	}
	group := &struct {
		GroupID string `json:"groupId"`
		Type    string `json:"type"`
	}{GroupID: "group-1"}
	early := make(chan struct{})
	go func() {
		a.Signal.OnMessage("+100", &signalcli.Envelope{SourceUUID: "owner", Timestamp: 1, DataMessage: &signalcli.DataMessage{Timestamp: 1, Message: "written while off", GroupInfo: group}})
		close(early)
	}()
	select {
	case <-early:
		t.Fatal("the message was handled before anything was ready")
	case <-time.After(50 * time.Millisecond):
	}
	if err = a.network("whatsapp").bridge.Start(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { done <- a.Run(ctx) }()
	a.wake()
	r.expect("m.text:written while off")
	a.network("whatsapp").bridge.Stop()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStricterSettingsAreLeftAlone(t *testing.T) {
	for _, now := range []types.PrivacySetting{types.PrivacySettingNone, types.PrivacySettingContacts, types.PrivacySettingContactBlacklist} {
		if !isPrivate(now, types.PrivacySettingContacts) {
			t.Errorf("%s is at least as strict as contacts", now)
		}
	}
	if isPrivate(types.PrivacySettingContacts, types.PrivacySettingNone) || isPrivate(types.PrivacySettingAll, types.PrivacySettingContacts) {
		t.Error("a looser setting counted as private")
	}
}

func TestConfigMistakes(t *testing.T) {
	for _, bad := range []string{"networks: []", "networks: [icq]", "networks: [whatsapp, whatsapp]", "networks: [telegram]",
		"networks: [discord]\ndiscord_servers: [general]", "networks: [whatsapp]\ncall_server: http://x"} {
		if _, err := config.Parse([]byte(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := config.Parse([]byte(config.Example)); err != nil {
		t.Error(err)
	}
}

func TestPanelTokenChangesEachStart(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadPanelToken(dir); err == nil {
		t.Fatal("a bridge that never started has no password")
	}
	first, err := NewPanelToken(dir)
	if err != nil || len(first) < 20 {
		t.Fatalf("token %q: %v", first, err)
	}
	if read, err := ReadPanelToken(dir); err != nil || read != first {
		t.Fatalf("read %q, %v; want %q", read, err, first)
	}
	second, err := NewPanelToken(dir)
	if err != nil || second == first {
		t.Fatalf("a restart must change the password: %q, %v", second, err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(dir, "panel-token")); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("others could read the password: %v %v", info.Mode(), err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".panel-token-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

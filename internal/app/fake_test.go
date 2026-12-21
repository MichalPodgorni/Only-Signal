package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/util/configupgrade"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/status"
	"maunium.net/go/mautrix/event"
)

// fakeSignal records what would have been sent through signal-cli.
type fakeSignal struct {
	calls  chan fakeCall
	mu     sync.Mutex
	ts     int64
	groups int
	reject bool
	left   map[string]bool // groups the owner has left
	asked  map[string]bool // groups with an invitation the owner hasn't answered
	errs   []error         // returned by the next sends
	link   string          // what startLink returns
	// offline is signal-cli after a start without internet: it lists no accounts.
	offline bool
	// number is the bot's account, if it isn't the usual one.
	number string
	// hook sees every call first, and may refuse it.
	hook func(method string, params map[string]any) error
}

type fakeCall struct {
	Method string
	Params map[string]any
	TS     int64
}

// set changes the stand-in while the bridge may be using it.
func (f *fakeSignal) set(change func(f *fakeSignal)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakeSignal) Call(_ context.Context, method string, params map[string]any, result any) error {
	f.mu.Lock()
	hook := f.hook
	f.mu.Unlock()
	if hook != nil {
		if err := hook(method, params); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ts++
	// Round-trip through JSON, so tests see what signal-cli would see.
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	call := fakeCall{Method: method, TS: f.ts}
	_ = json.Unmarshal(raw, &call.Params)
	var res any
	switch method {
	case "listAccounts":
		res = []map[string]any{{"number": "+100", "aci": "bot-aci"}}
		if f.number != "" {
			res = []map[string]any{{"number": f.number, "aci": "aci of " + f.number}}
		}
		if f.offline {
			res = []map[string]any{}
		}
	case "updateGroup":
		if params["groupId"] == nil {
			f.groups++
			res = map[string]any{"groupId": fmt.Sprintf("group-%d", f.groups)}
		}
	case "startLink":
		res = map[string]any{"deviceLinkUri": f.link}
	case "listGroups":
		pending := []map[string]any{}
		if group := params["groupId"].([]string)[0]; f.asked[group] {
			pending = append(pending, map[string]any{"uuid": "owner"})
		}
		res = []map[string]any{{"pendingMembers": pending}}
	case "send":
		kind := "SUCCESS"
		if f.reject {
			kind = "UNREGISTERED_FAILURE"
		}
		results := []map[string]any{{"type": kind}}
		if group, _ := params["groupId"].(string); f.left[group] || f.asked[group] {
			results = nil // what signal-cli does: no error, and no recipients
		}
		res = map[string]any{"timestamp": f.ts, "results": results}
		if len(f.errs) > 0 {
			err := f.errs[0]
			f.errs = f.errs[1:]
			return err
		}
	}
	f.calls <- call
	if result != nil && res != nil {
		raw, _ = json.Marshal(res)
		return json.Unmarshal(raw, result)
	}
	return nil
}

// next waits for a call to one of the given methods and returns it.
func (f *fakeSignal) next(t *testing.T, method string) fakeCall {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case call := <-f.calls:
			if call.Method == method {
				return call
			}
		case <-timeout:
			t.Fatalf("signal-cli was never asked to %s", method)
		}
	}
}

// fakeNetwork is a chat network that remembers what the bridge sent to it.
type fakeNetwork struct {
	br       *bridgev2.Bridge
	seen     chan string
	startErr error
	connects atomic.Int32
	// away is while the connection to the network is lost.
	away atomic.Bool
	// silent keeps it from reporting that it is connected. The engine reads that report
	// without a lock when a message has to wait, and the race detector objects.
	silent bool
	// slow holds up messages that start with that word, until something is sent to it.
	slow chan struct{}
	// missed is what the network has kept of each chat, oldest first.
	missed map[networkid.PortalID][]oldMessage
}

type oldMessage struct {
	id   networkid.MessageID
	at   time.Time
	text string
}

func (n *fakeNetwork) Init(br *bridgev2.Bridge)    { n.br = br }
func (n *fakeNetwork) Start(context.Context) error { return n.startErr }
func (n *fakeNetwork) GetName() bridgev2.BridgeName {
	return bridgev2.BridgeName{DisplayName: "Fake", NetworkID: "fake", BeeperBridgeType: "fake"}
}
func (n *fakeNetwork) GetDBMetaTypes() database.MetaTypes { return database.MetaTypes{} }
func (n *fakeNetwork) GetCapabilities() *bridgev2.NetworkGeneralCapabilities {
	return &bridgev2.NetworkGeneralCapabilities{}
}
func (n *fakeNetwork) GetConfig() (string, any, configupgrade.Upgrader) { return "", nil, nil }
func (n *fakeNetwork) GetBridgeInfoVersion() (int, int)                 { return 1, 1 }
func (n *fakeNetwork) GetLoginFlows() []bridgev2.LoginFlow {
	return []bridgev2.LoginFlow{{ID: "cookies"}}
}
func (n *fakeNetwork) CreateLogin(_ context.Context, user *bridgev2.User, _ string) (bridgev2.LoginProcess, error) {
	return &fakeLogin{n, user}, nil
}
func (n *fakeNetwork) LoadUserLogin(_ context.Context, login *bridgev2.UserLogin) error {
	login.Client = &fakeClient{n, login}
	return nil
}

type fakeLogin struct {
	n    *fakeNetwork
	user *bridgev2.User
}

func (l *fakeLogin) Cancel() {}
func (l *fakeLogin) Start(context.Context) (*bridgev2.LoginStep, error) {
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{
		URL: "https://example.com", Fields: []bridgev2.LoginCookieField{{ID: "xs", Required: true}, {ID: "c_user", Required: true}},
	}}, nil
}
func (l *fakeLogin) SubmitCookies(ctx context.Context, c map[string]string) (*bridgev2.LoginStep, error) {
	if c["xs"] != "secret%3A1" || c["c_user"] != "42" {
		return nil, fmt.Errorf("wrong cookies %v", c)
	}
	ul, err := l.user.NewLogin(ctx, &database.UserLogin{ID: "me", RemoteName: "Me"}, nil)
	if err != nil {
		return nil, err
	}
	if !l.n.silent {
		ul.BridgeState.Send(status.BridgeState{StateEvent: status.StateConnected})
	}
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete, CompleteParams: &bridgev2.LoginCompleteParams{UserLoginID: ul.ID, UserLogin: ul}}, nil
}

type fakeClient struct {
	n     *fakeNetwork
	login *bridgev2.UserLogin
}

func (c *fakeClient) Connect(context.Context)                               { c.n.connects.Add(1) }
func (c *fakeClient) Disconnect()                                           {}
func (c *fakeClient) IsLoggedIn() bool                                      { return !c.n.away.Load() }
func (c *fakeClient) LogoutRemote(context.Context)                          {}
func (c *fakeClient) IsThisUser(_ context.Context, u networkid.UserID) bool { return u == "me" }
func (c *fakeClient) GetChatInfo(_ context.Context, portal *bridgev2.Portal) (*bridgev2.ChatInfo, error) {
	typ, name := database.RoomTypeDM, "Anna"
	other := networkid.UserID("anna")
	if portal.ID == "family" {
		typ, name, other = database.RoomTypeDefault, "Family", ""
	}
	return &bridgev2.ChatInfo{Name: &name, Type: &typ, CanBackfill: true, Members: &bridgev2.ChatMemberList{
		IsFull: true, OtherUserID: other,
		MemberMap: bridgev2.ChatMemberMap{
			"anna": {EventSender: bridgev2.EventSender{Sender: "anna"}},
			"me":   {EventSender: bridgev2.EventSender{Sender: "me", IsFromMe: true}},
		},
	}}, nil
}

// FetchMessages hands over what came in while the bridge was off.
func (c *fakeClient) FetchMessages(_ context.Context, params bridgev2.FetchMessagesParams) (*bridgev2.FetchMessagesResponse, error) {
	resp := &bridgev2.FetchMessagesResponse{Forward: params.Forward}
	for _, m := range c.n.missed[params.Portal.ID] {
		resp.Messages = append(resp.Messages, &bridgev2.BackfillMessage{
			ID: m.id, Timestamp: m.at, Sender: bridgev2.EventSender{Sender: "anna"},
			ConvertedMessage: &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{{
				Type: event.EventMessage, Content: &event.MessageEventContent{MsgType: event.MsgText, Body: m.text},
			}}},
			Reactions: []*bridgev2.BackfillReaction{{Timestamp: m.at, Sender: bridgev2.EventSender{Sender: "me", IsFromMe: true}, Emoji: "👍"}},
		})
	}
	return resp, nil
}

func (c *fakeClient) GetUserInfo(_ context.Context, g *bridgev2.Ghost) (*bridgev2.UserInfo, error) {
	name := "Anna"
	if g.ID == "me" {
		name = "Me"
	}
	return &bridgev2.UserInfo{Name: &name}, nil
}
func (c *fakeClient) GetCapabilities(context.Context, *bridgev2.Portal) *event.RoomFeatures {
	any := map[string]event.CapabilitySupportLevel{"*/*": event.CapLevelFullySupported}
	return &event.RoomFeatures{
		ID: "fake", Reply: event.CapLevelFullySupported, Edit: event.CapLevelFullySupported,
		Delete: event.CapLevelFullySupported, Reaction: event.CapLevelFullySupported,
		File: event.FileFeatureMap{
			event.MsgImage: {MimeTypes: any, Caption: event.CapLevelFullySupported},
			event.MsgFile:  {MimeTypes: any, Caption: event.CapLevelDropped},
			event.MsgAudio: {MimeTypes: any, Caption: event.CapLevelDropped},
		},
	}
}

func (c *fakeClient) HandleMatrixMessage(ctx context.Context, msg *bridgev2.MatrixMessage) (*bridgev2.MatrixMessageResponse, error) {
	if msg.Content.Body == "please fail" {
		return nil, fmt.Errorf("server said no")
	}
	if strings.HasPrefix(msg.Content.Body, "slow") {
		select {
		case <-c.n.slow:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	seen := fmt.Sprintf("%s:%s", msg.Content.MsgType, msg.Content.Body)
	if msg.ReplyTo != nil {
		seen += " reply=" + string(msg.ReplyTo.ID)
	}
	if msg.Content.URL != "" {
		data, err := c.n.br.Bot.DownloadMedia(ctx, msg.Content.URL, nil)
		if err != nil {
			return nil, err
		}
		seen += " data=" + string(data)
	}
	c.n.seen <- seen
	return &bridgev2.MatrixMessageResponse{DB: &database.Message{ID: networkid.MessageID("mine-" + msg.Content.Body), SenderID: "me"}}, nil
}
func (c *fakeClient) HandleMatrixEdit(_ context.Context, msg *bridgev2.MatrixEdit) error {
	seen := "edit " + string(msg.EditTarget.ID) + ":" + msg.Content.Body
	if msg.Content.MsgType != event.MsgText {
		seen += " as " + string(msg.Content.MsgType) + " " + msg.Content.GetInfo().MimeType
	}
	c.n.seen <- seen
	return nil
}
func (c *fakeClient) HandleMatrixMessageRemove(_ context.Context, msg *bridgev2.MatrixMessageRemove) error {
	c.n.seen <- "delete " + string(msg.TargetMessage.ID)
	return nil
}
func (c *fakeClient) PreHandleMatrixReaction(_ context.Context, msg *bridgev2.MatrixReaction) (bridgev2.MatrixReactionPreResponse, error) {
	return bridgev2.MatrixReactionPreResponse{SenderID: "me", Emoji: msg.Content.RelatesTo.Key, MaxReactions: 1}, nil
}
func (c *fakeClient) HandleMatrixReaction(_ context.Context, msg *bridgev2.MatrixReaction) (*database.Reaction, error) {
	c.n.seen <- "react " + string(msg.TargetMessage.ID) + " " + msg.Content.RelatesTo.Key
	return &database.Reaction{}, nil
}
func (c *fakeClient) HandleMatrixReactionRemove(_ context.Context, msg *bridgev2.MatrixReactionRemove) error {
	c.n.seen <- "unreact " + string(msg.TargetReaction.MessageID)
	return nil
}

func (c *fakeClient) GetContactList(context.Context) ([]*bridgev2.ResolveIdentifierResponse, error) {
	var out []*bridgev2.ResolveIdentifierResponse
	for _, name := range []string{"Anna Nowak", "Ben"} {
		out = append(out, &bridgev2.ResolveIdentifierResponse{
			UserID: networkid.UserID(name), UserInfo: &bridgev2.UserInfo{Name: &name, Identifiers: []string{"tel:+48" + name[:1]}},
		})
	}
	return out, nil
}

// ResolveIdentifier and SearchUsers are questions to the network itself.
func (c *fakeClient) ResolveIdentifier(_ context.Context, who string, _ bool) (*bridgev2.ResolveIdentifierResponse, error) {
	c.n.seen <- "resolve " + who
	if who == "+48000000" {
		return nil, nil // has no account
	}
	return &bridgev2.ResolveIdentifierResponse{UserID: "anna", Chat: &bridgev2.CreateChatResponse{
		PortalKey: networkid.PortalKey{ID: "anna", Receiver: "me"},
	}}, nil
}
func (c *fakeClient) SearchUsers(_ context.Context, query string) ([]*bridgev2.ResolveIdentifierResponse, error) {
	c.n.seen <- "search " + query
	return nil, nil
}

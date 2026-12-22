package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/event"

	"only-signal/internal/config"
	"only-signal/internal/front"
	"only-signal/internal/signalcli"
)

// This plays many random minutes with the bridge: several chats at once, contacts and the
// owner write, send photos, correct, delete and react, Signal fails now and then, and the
// bridge restarts or crashes in the middle of it. In the end both sides have to show the same.
//
// For a longer run, with a trace of what happened where something went wrong:
//
//	ROUNDS=100 STEPS=600 go test -tags goolm -run TestRandomRounds ./internal/app

// ---- what the owner's phone shows

type sMsg struct {
	owner    bool
	ts       []int64 // the original, then one for each edit
	text     string
	files    []string
	deleted  bool
	reaction string // the bot's
	mine     string // the owner's
}

type sGroup struct {
	id, chat string
	msgs     []*sMsg
}

func (g *sGroup) find(owner bool, ts int64) *sMsg {
	for _, m := range g.msgs {
		if m.owner == owner && slices.Contains(m.ts, ts) {
			return m
		}
	}
	return nil
}

type randomSignal struct {
	mu       sync.Mutex
	rnd      *rand.Rand
	clock    int64
	groups   []*sGroup
	direct   []string
	problems []string
	fail     float64
	failed   int
}

func (s *randomSignal) problem(format string, args ...any) {
	s.problems = append(s.problems, fmt.Sprintf(format, args...))
}

func (s *randomSignal) group(id any) *sGroup {
	for _, g := range s.groups {
		if g.id == id {
			return g
		}
	}
	return nil
}

func (s *randomSignal) refuse() (error, map[string]any) {
	s.failed++
	bad := []map[string]any{{"type": "NETWORK_FAILURE"}}
	switch s.rnd.IntN(4) {
	case 0:
		return signalcli.ErrNotRunning, nil
	case 1:
		return &signalcli.RPCError{Code: signalcli.CodeIO, Message: "no route to host"}, nil
	case 2:
		raw, _ := json.Marshal(map[string]any{"response": map[string]any{"timestamp": 1, "results": bad}})
		return &signalcli.RPCError{Code: -1, Message: "Failed to send message", Data: raw}, nil
	}
	return nil, map[string]any{"timestamp": 1, "results": bad}
}

func asList(v any) []any { l, _ := v.([]any); return l }

func num(v any) int64 { f, _ := v.(float64); return int64(f) }

func (s *randomSignal) Call(_ context.Context, method string, params map[string]any, result any) error {
	s.mu.Lock()
	nap := time.Duration(s.rnd.IntN(2000)) * time.Microsecond
	s.mu.Unlock()
	time.Sleep(nap)
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	var p map[string]any
	_ = json.Unmarshal(raw, &p)
	s.clock++
	var res any
	switch method {
	case "listAccounts":
		res = []map[string]any{{"number": "+100", "aci": "bot-aci"}}
	case "updateGroup":
		if p["groupId"] == nil {
			if s.rnd.Float64() < s.fail {
				if err, _ := s.refuse(); err != nil {
					if rpc, ok := err.(*signalcli.RPCError); !ok || rpc.Code == signalcli.CodeIO {
						return err
					}
				}
			}
			chat, _, _ := strings.Cut(p["name"].(string), " ·")
			g := &sGroup{id: fmt.Sprintf("g%d", len(s.groups)), chat: chat}
			s.groups = append(s.groups, g)
			res = map[string]any{"groupId": g.id}
		}
	case "listGroups":
		res = []map[string]any{{"pendingMembers": []any{}}}
	case "send":
		if p["groupId"] == nil {
			s.direct = append(s.direct, fmt.Sprint(p["message"]))
			res = map[string]any{"timestamp": s.clock, "results": []map[string]any{{"type": "SUCCESS"}}}
			break
		}
		if s.rnd.Float64() < s.fail {
			err, bad := s.refuse()
			if err != nil {
				return err
			}
			res = bad
			break
		}
		g := s.group(p["groupId"])
		if g == nil {
			s.problem("message to unknown group %v", p)
			break
		}
		if quote := num(p["quoteTimestamp"]); quote != 0 && g.find(p["quoteAuthor"] == "owner", quote) == nil {
			s.problem("%s: quotes a message that isn't there: %v", g.chat, p)
		}
		body := fmt.Sprint(p["message"])
		var files []string
		for _, path := range asList(p["attachments"]) {
			data, err := os.ReadFile(path.(string))
			if err != nil {
				s.problem("%s: file can't be read: %v", g.chat, err)
			}
			files = append(files, string(data))
		}
		if edit := num(p["editTimestamp"]); edit != 0 {
			m := g.find(false, edit)
			if m == nil {
				s.problem("%s: edits a message that isn't there: %v", g.chat, p)
			} else {
				if m.ts[len(m.ts)-1] != edit {
					s.problem("%s: edits an old version: %v of %v", g.chat, p, m.ts)
				}
				m.ts, m.text = append(m.ts, s.clock), body
			}
		} else {
			g.msgs = append(g.msgs, &sMsg{ts: []int64{s.clock}, text: body, files: files})
		}
		res = map[string]any{"timestamp": s.clock, "results": []map[string]any{{"type": "SUCCESS"}}}
	case "sendReaction", "remoteDelete":
		if s.rnd.Float64() < s.fail {
			err, bad := s.refuse()
			if err != nil {
				return err
			}
			res = bad
			break
		}
		res = map[string]any{"timestamp": s.clock, "results": []map[string]any{{"type": "SUCCESS"}}}
		g := s.group(p["groupId"])
		if g == nil {
			s.problem("%s in unknown group %v", method, p)
			break
		}
		m := g.find(method == "sendReaction" && p["targetAuthor"] == "owner", num(p["targetTimestamp"]))
		if m == nil {
			s.problem("%s: %s on a message that isn't there: %v", g.chat, method, p)
		} else if method == "remoteDelete" {
			m.deleted = true
		} else if p["remove"] == true {
			m.reaction = ""
		} else {
			m.reaction = fmt.Sprint(p["emoji"])
		}
	}
	if result != nil && res != nil {
		raw, _ = json.Marshal(res)
		return json.Unmarshal(raw, result)
	}
	return nil
}

// orphan is about a message that the bridge sent without ever hearing that it arrived. It
// sends it again, so the owner has it twice. Here, only the second one counts.
func (s *randomSignal) orphan(ts int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.groups {
		if m := g.find(false, ts); m != nil {
			m.deleted = true
		}
	}
}

// line is one bridge's connection to Signal. Once it is cut, the bridge gets no answer any
// more, until it is gone.
type line struct {
	s         *randomSignal
	cut, gone chan struct{}
}

func (l *line) dead() bool {
	select {
	case <-l.cut:
		<-l.gone
		return true
	default:
		return false
	}
}

func (l *line) Call(ctx context.Context, method string, params map[string]any, result any) error {
	if l.dead() {
		return signalcli.ErrInterrupted
	}
	var answer json.RawMessage
	err := l.s.Call(ctx, method, params, &answer)
	if l.dead() {
		var sent struct{ Timestamp int64 }
		if method == "send" && err == nil && json.Unmarshal(answer, &sent) == nil {
			l.s.orphan(sent.Timestamp)
		}
		return signalcli.ErrInterrupted
	}
	if err != nil || result == nil || answer == nil {
		return err
	}
	return json.Unmarshal(answer, result)
}

// ---- what the other network knows

type reaction struct{ who, emoji string }

type nMsg struct {
	id        networkid.MessageID
	sender    string
	bridged   bool // came from Signal
	part      int
	at        time.Time
	text      string
	file      string
	deleted   bool
	reactions []reaction // by contacts, newest last
	mine      string
}

type randomNet struct {
	*fakeNetwork
	mu       sync.Mutex
	chats    map[string][]*nMsg
	n        int
	problems []string
}

func (n *randomNet) LoadUserLogin(_ context.Context, login *bridgev2.UserLogin) error {
	login.Client = &randomClient{fakeClient{n.fakeNetwork, login}, n}
	return nil
}

func (n *randomNet) get(chat string, id networkid.MessageID) *nMsg {
	for _, m := range n.chats[chat] {
		if m.id == id {
			return m
		}
	}
	n.problems = append(n.problems, fmt.Sprintf("%s: the bridge names an unknown message %s", chat, id))
	return &nMsg{}
}

type randomClient struct {
	fakeClient
	s *randomNet
}

func isGroup(chat string) bool { n, _ := strconv.Atoi(chat[1:]); return n%2 == 1 }

func (c *randomClient) GetChatInfo(_ context.Context, portal *bridgev2.Portal) (*bridgev2.ChatInfo, error) {
	typ, name, other := database.RoomTypeDM, string(portal.ID), networkid.UserID("anna")
	if isGroup(name) {
		typ, other = database.RoomTypeDefault, ""
	}
	return &bridgev2.ChatInfo{Name: &name, Type: &typ, Members: &bridgev2.ChatMemberList{IsFull: true, OtherUserID: other, MemberMap: bridgev2.ChatMemberMap{
		"anna": {EventSender: bridgev2.EventSender{Sender: "anna"}}, "me": {EventSender: bridgev2.EventSender{Sender: "me", IsFromMe: true}},
	}}}, nil
}
func (c *randomClient) GetUserInfo(_ context.Context, g *bridgev2.Ghost) (*bridgev2.UserInfo, error) {
	name := string(g.ID)
	return &bridgev2.UserInfo{Name: &name}, nil
}
func (c *randomClient) HandleMatrixMessage(ctx context.Context, msg *bridgev2.MatrixMessage) (*bridgev2.MatrixMessageResponse, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.n++
	ref, _ := front.ParseID(msg.Event.ID)
	m := &nMsg{id: networkid.MessageID(fmt.Sprintf("o%d", c.s.n)), sender: "me", bridged: true, text: msg.Content.Body, at: time.Now(), part: ref.Part}
	if msg.Content.URL != "" {
		data, err := c.n.br.Bot.DownloadMedia(ctx, msg.Content.URL, nil)
		if err != nil {
			return nil, err
		}
		if m.file = string(data); msg.Content.FileName == "" || msg.Content.FileName == msg.Content.Body {
			m.text = ""
		}
	}
	c.s.chats[string(msg.Portal.ID)] = append(c.s.chats[string(msg.Portal.ID)], m)
	return &bridgev2.MatrixMessageResponse{DB: &database.Message{ID: m.id, SenderID: "me", Timestamp: m.at}}, nil
}

// FetchMessages is the network's whole history of a chat.
func (c *randomClient) FetchMessages(ctx context.Context, params bridgev2.FetchMessagesParams) (*bridgev2.FetchMessagesResponse, error) {
	c.s.mu.Lock()
	var msgs []nMsg
	for _, m := range c.s.chats[string(params.Portal.ID)] {
		if !m.deleted {
			msgs = append(msgs, *m)
		}
	}
	c.s.mu.Unlock()
	resp := &bridgev2.FetchMessagesResponse{Forward: params.Forward}
	for _, m := range msgs {
		sender := bridgev2.EventSender{Sender: networkid.UserID(m.sender), IsFromMe: m.sender == "me"}
		intent, ok := params.Portal.GetIntentFor(ctx, sender, c.login, bridgev2.RemoteEventBackfill)
		if !ok {
			return nil, fmt.Errorf("no intent for %s", m.sender)
		}
		part, err := m.convert(ctx, intent)
		if err != nil {
			return nil, err
		}
		resp.Messages = append(resp.Messages, &bridgev2.BackfillMessage{ID: m.id, Timestamp: m.at, Sender: sender, ConvertedMessage: part})
	}
	return resp, nil
}

func (m nMsg) convert(ctx context.Context, intent bridgev2.MatrixAPI) (*bridgev2.ConvertedMessage, error) {
	content := &event.MessageEventContent{MsgType: event.MsgText, Body: m.text}
	if m.file != "" {
		uri, _, err := intent.UploadMedia(ctx, "", []byte(m.file), "p.jpg", "image/jpeg")
		if err != nil {
			return nil, err
		}
		content = &event.MessageEventContent{MsgType: event.MsgImage, Body: "p.jpg", FileName: "p.jpg", URL: uri, Info: &event.FileInfo{MimeType: "image/jpeg"}}
		if m.text != "" {
			content.Body = m.text
		}
	}
	return &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{{Type: event.EventMessage, Content: content}}}, nil
}
func (c *randomClient) HandleMatrixEdit(_ context.Context, msg *bridgev2.MatrixEdit) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.get(string(msg.Portal.ID), msg.EditTarget.ID).text = msg.Content.Body
	return nil
}
func (c *randomClient) HandleMatrixMessageRemove(_ context.Context, msg *bridgev2.MatrixMessageRemove) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.get(string(msg.Portal.ID), msg.TargetMessage.ID).deleted = true
	return nil
}
func (c *randomClient) HandleMatrixReaction(_ context.Context, msg *bridgev2.MatrixReaction) (*database.Reaction, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.get(string(msg.Portal.ID), msg.TargetMessage.ID).mine = msg.Content.RelatesTo.Key
	return &database.Reaction{}, nil
}
func (c *randomClient) HandleMatrixReactionRemove(_ context.Context, msg *bridgev2.MatrixReactionRemove) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.get(string(msg.Portal.ID), msg.TargetReaction.MessageID).mine = ""
	return nil
}

// ---- both together

type world struct {
	*testing.T
	app    *App
	name   string
	cfg    config.Config
	files  string // where signal-cli puts what it receives
	signal *randomSignal
	line   *line
	net    *randomNet
	owner  chan *signalcli.Envelope
	clock  int64
	n      int
	trace  []string
	// onlyNew is while nobody edits, deletes or reacts.
	onlyNew bool
}

func (w *world) start() {
	cfg := w.cfg
	a, err := New(&cfg, zerolog.New(os.Stderr).Level(zerolog.Disabled))
	if err != nil {
		w.Fatal(err)
	}
	w.files = filepath.Join(cfg.DataDir, "signal", "attachments")
	if err := os.MkdirAll(w.files, 0o700); err != nil {
		w.Fatal(err)
	}
	a.notice = func(string, string) {}
	w.line = &line{w.signal, make(chan struct{}), make(chan struct{})}
	a.Hub.Signal = w.line
	ctx := context.Background()
	if err = a.addNetwork(ctx, w.name, w.net, nil); err != nil {
		w.Fatal(err)
	}
	if err = a.refreshIdentity(ctx); err != nil {
		w.Fatal(err)
	}
	a.startNetworks(ctx)
	w.app = a
	w.owner = make(chan *signalcli.Envelope, 100000)
	go func(in chan *signalcli.Envelope) {
		for env := range in {
			a.Hub.HandleEnvelope("+100", env)
		}
	}(w.owner)
}

func (w *world) stop() {
	close(w.owner)
	w.app.stopNetworks()
	w.app.Hub.Store.Close()
}

// crash ends the bridge in the middle of what it is doing. The next one goes on with what
// is on the disk.
func (w *world) crash() {
	close(w.line.cut)
	found := func() (files map[string]os.FileInfo, state string) {
		files = map[string]os.FileInfo{}
		for _, name := range []string{"only-signal.db", "only-signal.db-wal", w.name + ".db", w.name + ".db-wal"} {
			if info, err := os.Stat(filepath.Join(w.cfg.DataDir, name)); err == nil {
				files[name] = info
				state += fmt.Sprint(name, info.Size(), info.ModTime().UnixNano())
			}
		}
		return files, state
	}
	files, last := found()
	for still := 0; still < 10; still++ { // what was answered before still gets written down
		time.Sleep(10 * time.Millisecond)
		var now string
		if files, now = found(); now != last {
			still, last = 0, now
		}
	}
	disk := w.TempDir()
	for name := range files {
		data, err := os.ReadFile(filepath.Join(w.cfg.DataDir, name))
		if err == nil {
			err = os.WriteFile(filepath.Join(disk, name), data, 0o600)
		}
		if err != nil {
			w.Fatal(err)
		}
	}
	w.cfg.DataDir = disk
	close(w.line.gone)
	w.stop()
}

func (w *world) login() *bridgev2.UserLogin {
	l, err := w.app.login(context.Background(), w.name)
	if err != nil {
		w.Fatal(err)
	}
	return l
}

func (w *world) note(format string, args ...any) {
	w.trace = append(w.trace, fmt.Sprintf(format, args...))
}

// remoteStep is something a contact does, or the owner on another phone.
func (w *world) remoteStep(rnd *rand.Rand, chat string) {
	// Handed over without the lock: a full queue waits for the bridge, which needs it.
	if evt := w.remoteEvent(rnd, chat); evt != nil {
		w.net.br.QueueRemoteEvent(w.login(), evt)
	}
}

func did(kind bridgev2.RemoteEventType, chat, who string) simplevent.EventMeta {
	return simplevent.EventMeta{Type: kind, PortalKey: networkid.PortalKey{ID: networkid.PortalID(chat), Receiver: "me"},
		Sender: bridgev2.EventSender{Sender: networkid.UserID(who), IsFromMe: who == "me"}, CreatePortal: true, Timestamp: time.Now()}
}

func (w *world) writes(rnd *rand.Rand, chat, who string) bridgev2.RemoteEvent {
	w.net.mu.Lock()
	defer w.net.mu.Unlock()
	w.n++
	return w.newMessage(rnd, chat, who)
}

func (w *world) newMessage(rnd *rand.Rand, chat, who string) bridgev2.RemoteEvent {
	m := &nMsg{id: networkid.MessageID(fmt.Sprintf("r%d", w.n)), sender: who, text: fmt.Sprintf("r%d", w.n), at: time.Now()}
	if rnd.IntN(4) == 0 {
		if m.file = "photo " + m.text; rnd.IntN(2) == 0 {
			m.text = ""
		}
	}
	w.net.chats[chat] = append(w.net.chats[chat], m)
	now := *m
	w.note("%s %s writes %s %s", chat, who, m.text, m.file)
	msg := &simplevent.Message[any]{EventMeta: did(bridgev2.RemoteEventMessage, chat, who), ID: m.id,
		ConvertMessageFunc: func(ctx context.Context, _ *bridgev2.Portal, intent bridgev2.MatrixAPI, _ any) (*bridgev2.ConvertedMessage, error) {
			return now.convert(ctx, intent)
		}}
	msg.Timestamp = m.at
	return msg
}

func (w *world) remoteEvent(rnd *rand.Rand, chat string) bridgev2.RemoteEvent {
	w.net.mu.Lock()
	defer w.net.mu.Unlock()
	who := []string{"anna", "anna", "ben", "me"}[rnd.IntN(4)]
	if !isGroup(chat) && who == "ben" {
		who = "anna"
	}
	var own, all []*nMsg
	for _, m := range w.net.chats[chat] {
		if !m.deleted && m.part == 0 {
			all = append(all, m)
			if m.sender == who && !m.bridged {
				own = append(own, m)
			}
		}
	}
	w.n++
	op := rnd.IntN(10)
	if w.onlyNew {
		op = 0
	}
	switch {
	case op < 5 || len(own) == 0: // a new message
		return w.newMessage(rnd, chat, who)
	case op < 7: // an edit
		m := own[rnd.IntN(len(own))]
		m.text = fmt.Sprintf("%s e%d", m.id, w.n)
		body := &event.MessageEventContent{MsgType: event.MsgText, Body: m.text}
		if m.file != "" {
			body.MsgType, body.FileName, body.Info = event.MsgImage, "p.jpg", &event.FileInfo{MimeType: "image/jpeg"}
		}
		w.note("%s %s edits to %s", chat, who, m.text)
		return (&simplevent.Message[any]{EventMeta: did(bridgev2.RemoteEventEdit, chat, who), ID: m.id, TargetMessage: m.id,
			ConvertEditFunc: func(_ context.Context, _ *bridgev2.Portal, _ bridgev2.MatrixAPI, existing []*database.Message, _ any) (*bridgev2.ConvertedEdit, error) {
				return &bridgev2.ConvertedEdit{ModifiedParts: []*bridgev2.ConvertedEditPart{{Part: existing[0], Type: event.EventMessage, Content: body}}}, nil
			}})
	case op < 8: // a deletion
		m := own[rnd.IntN(len(own))]
		m.deleted = true
		w.note("%s %s deletes %s", chat, who, m.id)
		return (&simplevent.MessageRemove{EventMeta: did(bridgev2.RemoteEventMessageRemove, chat, who), TargetMessage: m.id})
	default: // a reaction, or taking it back
		if who == "me" {
			return nil
		}
		m := all[rnd.IntN(len(all))]
		had, before := slices.IndexFunc(m.reactions, func(r reaction) bool { return r.who == who }), ""
		if had >= 0 {
			before = m.reactions[had].emoji
			m.reactions = slices.Delete(m.reactions, had, had+1)
			if rnd.IntN(2) == 0 {
				w.note("%s %s takes back the reaction to %s", chat, who, m.id)
				return (&simplevent.Reaction{EventMeta: did(bridgev2.RemoteEventReactionRemove, chat, who), TargetMessage: m.id})
			}
		}
		emoji := before
		for emoji == before {
			emoji = []string{"👍", "😂", "🎉", "😮"}[rnd.IntN(4)]
		}
		m.reactions = append(m.reactions, reaction{who, emoji})
		w.note("%s %s reacts to %s with %s", chat, who, m.id, emoji)
		return (&simplevent.Reaction{EventMeta: did(bridgev2.RemoteEventReaction, chat, who), TargetMessage: m.id, Emoji: emoji})
	}
}

// ownerStep is something the owner does in Signal.
func (w *world) ownerStep(rnd *rand.Rand, chat string) {
	w.signal.mu.Lock()
	defer w.signal.mu.Unlock()
	var g *sGroup
	for _, x := range w.signal.groups {
		if x.chat == chat {
			g = x
		}
	}
	if g == nil || len(g.msgs) == 0 {
		return // nobody wrote yet. An empty group may still be in the making
	}
	var own, all []*sMsg
	for _, m := range g.msgs {
		if !m.deleted {
			all = append(all, m)
			if m.owner {
				own = append(own, m)
			}
		}
	}
	w.signal.clock++
	w.n++
	ts := w.signal.clock
	msg := &signalcli.DataMessage{Timestamp: ts}
	msg.GroupInfo = &struct {
		GroupID string `json:"groupId"`
		Type    string `json:"type"`
	}{GroupID: g.id}
	env := &signalcli.Envelope{SourceUUID: "owner", Timestamp: ts, DataMessage: msg}
	author := func(m *sMsg) string {
		if m.owner {
			return "owner"
		}
		return "bot-aci"
	}
	switch op := rnd.IntN(10); {
	case op < 5 || len(own) == 0:
		m := &sMsg{owner: true, ts: []int64{ts}, text: fmt.Sprintf("o%d", w.n)}
		if rnd.IntN(4) == 0 {
			kinds := []string{"jpg image/jpeg", "jpg image/jpeg", "pdf application/pdf"}
			for i := range 1 + rnd.IntN(3) {
				ext, mime, _ := strings.Cut(kinds[rnd.IntN(3)], " ")
				name := fmt.Sprintf("%s-%d.%s", m.text, i, ext)
				if err := os.WriteFile(filepath.Join(w.files, name), []byte(name), 0o600); err != nil {
					w.Error(err)
				}
				m.files = append(m.files, name)
				msg.Attachments = append(msg.Attachments, signalcli.Attachment{ID: name, ContentType: mime})
			}
			if rnd.IntN(2) == 0 {
				m.text = ""
			}
		}
		msg.Message = m.text
		if len(all) > 0 && rnd.IntN(3) == 0 {
			q := all[rnd.IntN(len(all))]
			msg.Quote = &signalcli.Quote{ID: q.ts[rnd.IntN(len(q.ts))], AuthorUUID: author(q)}
		}
		g.msgs = append(g.msgs, m)
		w.note("%s owner writes %s %v", chat, m.text, m.files)
	case op < 7:
		m := own[rnd.IntN(len(own))]
		if m.text == "" {
			return // there is nothing to edit
		}
		m.text = fmt.Sprintf("%s+%d", m.text, w.n)
		msg.Message = m.text
		env.DataMessage = nil
		env.EditMessage = &signalcli.EditMessage{TargetSentTimestamp: m.ts[len(m.ts)-1], DataMessage: msg}
		m.ts = append(m.ts, ts)
		w.note("%s owner edits to %s", chat, m.text)
	case op < 8:
		m := own[rnd.IntN(len(own))]
		m.deleted = true
		msg.RemoteDelete = &struct {
			TargetTimestamp int64 `json:"targetTimestamp"`
			Timestamp       int64 `json:"timestamp"`
		}{TargetTimestamp: m.ts[rnd.IntN(len(m.ts))]}
		w.note("%s owner deletes %s", chat, m.text)
	default:
		m := all[rnd.IntN(len(all))]
		msg.Reaction = &signalcli.Reaction{TargetAuthorUUID: author(m), TargetSentTimestamp: m.ts[rnd.IntN(len(m.ts))]}
		if m.mine != "" && rnd.IntN(2) == 0 {
			msg.Reaction.Emoji, msg.Reaction.IsRemove, m.mine = m.mine, true, ""
			w.note("%s owner takes back the reaction to %s", chat, m.text)
		} else {
			m.mine = []string{"❤", "👎", "😡", "🙏"}[rnd.IntN(4)]
			msg.Reaction.Emoji = m.mine
			w.note("%s owner reacts to %s with %s", chat, m.text, m.mine)
		}
	}
	w.owner <- env
}

// offline stops the bridge while messages are coming in, lets more arrive while it is off,
// and has the network mention each chat again afterwards. That may happen again before the
// bridge has caught up.
func (w *world) offline(rnd *rand.Rand) {
	var chats []string
	w.signal.mu.Lock()
	for _, g := range w.signal.groups {
		chats = append(chats, g.chat)
	}
	w.signal.mu.Unlock()
	w.onlyNew = true
	defer func() { w.onlyNew = false }()
	for range 1 + rnd.IntN(4) {
		if len(chats) > 0 {
			for range rnd.IntN(60) {
				w.remoteStep(rnd, chats[rnd.IntN(len(chats))])
			}
			time.Sleep(time.Duration(rnd.IntN(40)) * time.Millisecond)
		}
		if rnd.IntN(2) == 0 {
			w.stop()
			w.note("STOP")
		} else {
			w.crash()
			w.note("CRASH")
		}
		if len(chats) > 0 {
			for range rnd.IntN(12) {
				w.remoteEvent(rnd, chats[rnd.IntN(len(chats))]) // nobody hears it
			}
		}
		w.start()
		w.note("START")
		for _, chat := range chats {
			w.net.br.QueueRemoteEvent(w.login(), &simplevent.ChatResync{
				EventMeta:              simplevent.EventMeta{Type: bridgev2.RemoteEventChatResync, CreatePortal: true, PortalKey: networkid.PortalKey{ID: networkid.PortalID(chat), Receiver: "me"}},
				CheckNeedsBackfillFunc: func(context.Context, *database.Message) (bool, error) { return true, nil },
			})
		}
	}
}

// differences compares what both sides show.
func (w *world) differences() (out []string) {
	w.signal.mu.Lock()
	defer w.signal.mu.Unlock()
	w.net.mu.Lock()
	defer w.net.mu.Unlock()
	show := func(text, file, reaction, mine string) string {
		return fmt.Sprintf("%s {%s} [%s] [%s]", text, file, strings.TrimSuffix(reaction, "\ufe0f"), strings.TrimSuffix(mine, "\ufe0f"))
	}
	for i := range len(w.net.chats) {
		chat := fmt.Sprintf("c%d", i)
		var theirs, ours [2][]string // [0] shown by the bot, [1] written by the owner
		for _, m := range w.net.chats[chat] {
			if m.deleted {
				continue
			}
			text, side := m.text, 1
			if !m.bridged {
				side = 0
				if m.sender == "me" {
					text = strings.TrimSpace("You, on another device\n" + text)
				} else if isGroup(chat) {
					text = strings.TrimSpace(m.sender + "\n" + text)
				}
			}
			last := ""
			if len(m.reactions) > 0 {
				last = m.reactions[len(m.reactions)-1].emoji
			}
			theirs[side] = append(theirs[side], show(text, m.file, last, m.mine))
		}
		for _, g := range w.signal.groups {
			if g.chat != chat {
				continue
			}
			for _, m := range g.msgs {
				if m.deleted {
					continue
				} else if !m.owner {
					ours[0] = append(ours[0], show(m.text, strings.Join(m.files, ","), m.reaction, m.mine))
					continue
				}
				// A text goes along with a photo, but not with other files.
				parts := make([][2]string, 0, 4)
				for i, file := range m.files {
					parts = append(parts, [2]string{"", file})
					if i == 0 && strings.HasSuffix(file, ".jpg") {
						parts[0][0] = m.text
					}
				}
				if m.text != "" && (len(parts) == 0 || parts[0][0] == "") {
					parts = append(parts, [2]string{m.text, ""})
				}
				for i, part := range parts {
					if i == 0 {
						ours[1] = append(ours[1], show(part[0], part[1], m.reaction, m.mine))
					} else {
						ours[1] = append(ours[1], show(part[0], part[1], "", ""))
					}
				}
			}
		}
		for side, what := range []string{"from contacts", "from the owner"} {
			a, b := theirs[side], ours[side]
			if slices.Equal(a, b) {
				continue
			}
			out = append(out, fmt.Sprintf("%s %s: network has %d, Signal has %d", chat, what, len(a), len(b)))
			for j := range max(len(a), len(b)) {
				x, y := "-", "-"
				if j < len(a) {
					x = a[j]
				}
				if j < len(b) {
					y = b[j]
				}
				if x != y {
					out = append(out, fmt.Sprintf("    #%d network %q, Signal %q", j, x, y))
					if len(out) > 12 {
						return out
					}
				}
			}
		}
	}
	return out
}

func (w *world) settle(limit time.Duration) []string {
	for deadline := time.Now().Add(limit); ; time.Sleep(50 * time.Millisecond) {
		diff := w.differences()
		if len(diff) == 0 || time.Now().After(deadline) {
			return diff
		}
	}
}

func raceDetector() bool {
	info, _ := debug.ReadBuildInfo()
	return info != nil && slices.Contains(info.Settings, debug.BuildSetting{Key: "-race", Value: "true"})
}

func TestRandomRounds(t *testing.T) {
	env := func(name string, def int) int {
		if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
			return n
		}
		return def
	}
	first, count, steps := env("FIRST", 3), env("ROUNDS", 2), env("STEPS", 80)
	for seed := first; seed < first+count; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			rnd := rand.New(rand.NewPCG(uint64(seed), 1))
			name := []string{"whatsapp", "messenger"}[seed%2]
			cfg, err := config.Parse([]byte("networks: [" + name + "]"))
			if err != nil {
				t.Fatal(err)
			}
			cfg.DataDir = t.TempDir()
			w := &world{T: t, name: name, cfg: *cfg, signal: &randomSignal{rnd: rand.New(rand.NewPCG(uint64(seed), 2)), clock: time.Now().UnixMilli()},
				net: &randomNet{fakeNetwork: &fakeNetwork{seen: make(chan string, 64)}, chats: map[string][]*nMsg{}}}
			w.start()
			w.owner <- &signalcli.Envelope{SourceUUID: "owner", Timestamp: 5, DataMessage: &signalcli.DataMessage{Timestamp: 5, Message: w.app.pairCode}}
			for !w.app.paired() {
				time.Sleep(time.Millisecond)
			}
			w.app.startNetworks(context.Background())
			if err := w.app.startLogin(name, "cookies"); err != nil {
				t.Fatal(err)
			}
			wait := func(state string) {
				for w.app.loginView(name).State != state {
					time.Sleep(time.Millisecond)
				}
			}
			wait("cookies")
			if err := w.app.submitLogin(name, map[string]string{"pasted": "c_user=42; xs=secret%3A1"}); err != nil {
				t.Fatal(err)
			}
			wait("done")
			w.signal.mu.Lock()
			w.signal.fail = []float64{0, 0.03, 0.15}[seed%3]
			w.signal.mu.Unlock()
			chats := 2 + rnd.IntN(8)
			for i := range chats {
				chat := fmt.Sprintf("c%d", i)
				w.net.mu.Lock()
				w.net.chats[chat] = nil
				w.net.mu.Unlock()
				if !raceDetector() {
					continue
				}
				// It objects to how the engine makes several chats at once, as that reads a
				// contact's details without a lock.
				for _, who := range []string{"anna", "ben", "me"} {
					w.net.br.QueueRemoteEvent(w.login(), w.writes(rnd, chat, who))
					if diff := w.settle(30 * time.Second); len(diff) > 0 {
						t.Fatal(strings.Join(diff, "\n"))
					}
				}
			}
			var diff []string
			for step := range steps {
				chat := fmt.Sprintf("c%d", rnd.IntN(chats))
				if rnd.IntN(2) == 0 {
					w.remoteStep(rnd, chat)
				} else {
					w.ownerStep(rnd, chat)
				}
				if rnd.IntN(4) == 0 {
					time.Sleep(time.Duration(rnd.IntN(4000)) * time.Microsecond)
				}
				if step%(steps/5) == steps/5-1 {
					if diff = w.settle(90 * time.Second); len(diff) > 0 {
						break
					}
					if name == "messenger" {
						w.offline(rnd)
					} else {
						w.stop()
						w.start()
						w.note("RESTART")
					}
				}
			}
			if len(diff) == 0 {
				diff = w.settle(90 * time.Second)
			}
			w.signal.mu.Lock()
			w.net.mu.Lock()
			problems := append(slices.Clone(w.signal.problems), w.net.problems...)
			direct := slices.Clone(w.signal.direct)
			failed := w.signal.failed
			w.net.mu.Unlock()
			w.signal.mu.Unlock()
			for _, d := range direct {
				if strings.Contains(d, "⚠️") {
					problems = append(problems, "warning: "+strings.ReplaceAll(d, "\n", " / "))
				}
			}
			if len(diff)+len(problems) > 0 {
				t.Errorf("seed %d (%d chats, %d failures):\n  %s", seed, chats, failed, strings.Join(append(diff, problems[:min(len(problems), 12)]...), "\n  "))
				t.Log(strings.Join(w.trace, "\n"))
			}
			w.stop()
		})
	}
}

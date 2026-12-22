// Package front is a mautrix "Matrix connector" that has no Matrix in it: every
// chat from another network becomes a Signal group with only you and your bot.
package front

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"only-signal/internal/i18n"
	"only-signal/internal/signalcli"
)

// Names are what people call the networks.
var Names = map[string]string{
	"whatsapp": "WhatsApp", "messenger": "Messenger", "instagram": "Instagram", "telegram": "Telegram", "discord": "Discord",
}

// Labels are added to group names so you can tell networks apart.
var Labels = map[string]string{"whatsapp": "WA", "messenger": "FB", "instagram": "IG", "telegram": "TG", "discord": "DC"}

type RPC interface {
	Call(ctx context.Context, method string, params map[string]any, result any) error
}

var ErrNotSetUp = i18n.Error("Signal is not set up yet")

// Hub is the Signal side, shared by all networks.
type Hub struct {
	Signal RPC
	Store  *Store
	Media  *Media
	Log    zerolog.Logger

	// OnControl gets messages the owner sends to the bot directly.
	OnControl func(ctx context.Context, text string)
	// OnStranger gets direct messages while no owner is paired.
	OnStranger func(ctx context.Context, env *signalcli.Envelope)
	// OnRoomCommand gets "/..." messages sent inside a bridged chat. It returns
	// false to have the text delivered as a normal message.
	OnRoomCommand func(ctx context.Context, room *Room, text string) bool
	// OnBlocked is called when Signal stops delivering until the owner does something.
	OnBlocked func()
	// Stopping ends when the bridge stops, and nothing can wait for Signal any longer.
	Stopping context.Context

	mu         sync.Mutex
	account    signalcli.Account
	owner      string
	connectors map[string]*Connector
	blocked    Blocked
	away       bool

	roomLocks map[id.RoomID]*sync.Mutex   // see lockRoom
	lines     map[id.RoomID]chan struct{} // see queue
	recent    recent
	sendLimit limiter
	// missedChecked is set while there are no missed messages left to report.
	missedChecked atomic.Bool
	reporting     sync.Mutex   // one report at a time, or both would count the same messages
	showing       atomic.Int32 // see Settle
}

func (h *Hub) AddConnector(c *Connector) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.connectors == nil {
		h.connectors = map[string]*Connector{}
	}
	h.connectors[c.Network] = c
}

func (h *Hub) Connector(network string) *Connector {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.connectors[network]
}

func (h *Hub) SetIdentity(account signalcli.Account, owner string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.account, h.owner = account, owner
}

func (h *Hub) Identity() (account signalcli.Account, owner string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.account, h.owner
}

// ErrAway means signal-cli didn't load the bot's account, normally because there was no
// internet connection when it started.
var ErrAway = i18n.Error("the bot's Signal account can't be reached")

// SetAway holds back what is meant for Signal while the bot's account can't be used.
// What the owner writes is still handled, as the account itself is the same.
func (h *Hub) SetAway(away bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.away = away
}

func (h *Hub) Away() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.away
}

// lockRoom is held while a chat's group is made or changed. Each chat has its own lock,
// as making a group takes minutes while Signal can't be reached.
func (h *Hub) lockRoom(room id.RoomID) (unlock func()) {
	h.mu.Lock()
	lock := h.roomLocks[room]
	if lock == nil {
		if h.roomLocks == nil {
			h.roomLocks = map[id.RoomID]*sync.Mutex{}
		}
		lock = &sync.Mutex{}
		h.roomLocks[room] = lock
	}
	h.mu.Unlock()
	lock.Lock()
	return lock.Unlock
}

// SetSince notes when the owner connected a network. What was written before stays in
// the original app, or the first connection would bring years of messages with it.
func (h *Hub) SetSince(ctx context.Context, network string, at time.Time) error {
	return h.Store.Set(ctx, "since:"+network, strconv.FormatInt(at.UnixMilli(), 10))
}

// Since returns false if it isn't known.
func (h *Hub) Since(ctx context.Context, network string) (time.Time, bool) {
	ms, err := strconv.ParseInt(h.Store.Get(ctx, "since:"+network), 10, 64)
	return time.UnixMilli(ms), err == nil
}

// Everything that goes out through Signal's servers counts against its limit, so a
// flood of reactions, deletions or group changes is paced like one of messages.
var (
	paced = map[string]bool{"send": true, "sendReaction": true, "remoteDelete": true, "updateGroup": true, "quitGroup": true}
	// Only nice to have: while the limit is used up these are skipped, not queued
	// in front of real messages.
	skippable = map[string]bool{"sendTyping": true, "sendReceipt": true}
)

func (h *Hub) call(ctx context.Context, method string, params map[string]any, result any) error {
	account, owner := h.Identity()
	if account.ID() == "" || owner == "" {
		return ErrNotSetUp
	}
	if h.Away() {
		return ErrAway
	}
	if paced[method] {
		waiting, cancel := h.patient(ctx)
		defer cancel()
		if err := h.sendLimit.wait(waiting); err != nil {
			return err
		}
	} else if skippable[method] && !h.sendLimit.take() {
		return nil
	}
	params["account"] = account.ID()
	err := h.Signal.Call(ctx, method, params, result)
	var rpc *signalcli.RPCError
	if errors.As(err, &rpc) && rpc.Code == signalcli.CodeRateLimit {
		h.sendLimit.slowDown()
	}
	return err
}

type sendResult struct {
	Timestamp int64 `json:"timestamp"`
	Results   []struct {
		Type              string `json:"type"`
		Token             string `json:"token"`
		RetryAfterSeconds int64  `json:"retryAfterSeconds"`
	} `json:"results"`
}

// Blocked is a Signal problem that only the owner can solve, in the control panel.
type Blocked struct {
	// Kind is "captcha" when Signal wants proof that a human is involved, and
	// "identity" when the owner's safety number has changed.
	Kind  string
	Token string
}

func (h *Hub) Blocked() Blocked {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.blocked
}

func (h *Hub) SetBlocked(b Blocked) {
	h.mu.Lock()
	isNew := b.Kind != "" && b.Kind != h.blocked.Kind
	h.blocked = b
	h.mu.Unlock()
	if isNew && h.OnBlocked != nil {
		h.OnBlocked()
	}
}

var (
	errNobody   = i18n.Error("nobody is in the Signal group")
	errStopping = i18n.Error("only-signal was stopped")
	errReplaced = i18n.Error("the bot has a new owner or a new account")
	// How long to keep trying to deliver a message while Signal is unreachable.
	sendPatience = 15 * time.Minute
)

// patient limits how long to wait for something. When the bridge stops, that is over at
// once. It isn't meant for the requests to signal-cli: one that has begun may still get
// through, and then has to count.
func (h *Hub) patient(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, sendPatience)
	if h.Stopping == nil {
		return ctx, cancel
	}
	forget := context.AfterFunc(h.Stopping, cancel)
	return ctx, func() { forget(); cancel() }
}

// isStopping is true once nothing new may go to Signal. It has to be nothing at all: if a
// message got through after one that was dropped, its network would go on from there after
// the next start, and the dropped one would never come again.
func (h *Hub) isStopping() bool { return h.Stopping != nil && h.Stopping.Err() != nil }

// unchanged is false once the bot has a new owner or a new account. Every chat has a new
// group then, and nothing may go to the old one any more.
func (h *Hub) unchanged(account signalcli.Account, owner string) bool {
	nowAccount, nowOwner := h.Identity()
	return nowAccount.ID() == account.ID() && nowOwner == owner
}

// Settle waits until no message is on its way to Signal. The engine leaves those that
// take long to the background, and may go on with the next one there. So it has to stay
// quiet for a moment.
func (h *Hub) Settle(ctx context.Context) {
	for quiet := 0; quiet < 10 && ctx.Err() == nil; time.Sleep(5 * time.Millisecond) {
		if quiet++; h.Waiting() > 0 {
			quiet = 0
		}
	}
}

// Waiting is how many messages are on their way to Signal.
func (h *Hub) Waiting() int { return int(h.showing.Load()) }

// send delivers one message. While Signal is unreachable, asks us to slow down, or
// waits for the owner to solve something, it keeps trying for a good while.
func (h *Hub) send(ctx context.Context, params map[string]any) (int64, error) {
	return h.persist(ctx, "send", params)
}

// persist is send for everything that signal-cli answers in the same way.
func (h *Hub) persist(ctx context.Context, method string, params map[string]any) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, sendPatience)
	defer cancel()
	waiting, done := h.patient(ctx)
	defer done()
	account, owner := h.Identity()
	for wait := time.Second; ; wait = min(wait*2, 30*time.Second) {
		if h.isStopping() {
			return 0, errStopping
		} else if !h.unchanged(account, owner) {
			return 0, errReplaced
		}
		var res sendResult
		err := h.call(ctx, method, params, &res)
		var rpc *signalcli.RPCError
		if errors.As(err, &rpc) {
			// A failed send still says what happened to each recipient.
			var data struct {
				Response sendResult `json:"response"`
			}
			_ = json.Unmarshal(rpc.Data, &data)
			res = data.Response
		}
		failed, pause := "", wait
		for _, r := range res.Results {
			if r.Type == "" || r.Type == "SUCCESS" {
				continue
			}
			failed = r.Type
			pause = max(pause, min(time.Duration(r.RetryAfterSeconds)*time.Second, 2*time.Minute))
			switch {
			case r.Token != "":
				h.SetBlocked(Blocked{Kind: "captcha", Token: r.Token})
			case r.Type == "IDENTITY_FAILURE":
				h.SetBlocked(Blocked{Kind: "identity"})
			}
		}
		if err == nil && failed == "" {
			h.SetBlocked(Blocked{})
			h.ReportMissed(ctx)
			if len(res.Results) == 0 && params["groupId"] != nil {
				return 0, errNobody
			}
			return res.Timestamp, nil
		}
		retry := failed == "NETWORK_FAILURE" || failed == "RATE_LIMIT_FAILURE" || failed == "IDENTITY_FAILURE" || canRetry(err)
		if failed != "" {
			err = i18n.Errorf("Signal did not accept the message: %s", failed)
		}
		if !retry {
			return 0, err
		}
		select {
		case <-waiting.Done():
			return 0, err
		case <-time.After(pause):
		}
	}
}

// missed notes that a message from someone else was given up on.
func (h *Hub) missed(ctx context.Context, room id.RoomID, why error) {
	h.Log.Warn().Err(why).Msg("Gave up on a message for Signal")
	if err := h.Store.AddMissed(context.WithoutCancel(ctx), room, 1); err != nil {
		h.Log.Err(err).Msg("Failed to note a missed message")
	}
	h.missedChecked.Store(false)
}

// ReportMissed tells the owner, once Signal works, what didn't arrive in either
// direction. Otherwise they would never know.
func (h *Hub) ReportMissed(ctx context.Context) {
	if h.missedChecked.Swap(true) {
		return
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		h.reporting.Lock()
		defer h.reporting.Unlock()
		if !h.tellMissed(ctx) || !h.tellCutOff(ctx) {
			h.missedChecked.Store(false)
		}
	}()
}

func (h *Hub) chatName(ctx context.Context, roomID id.RoomID) string {
	if room, err := h.Store.Room(ctx, roomID); err == nil && room != nil {
		return groupName(room)
	}
	return i18n.T("A chat that is gone")
}

// shorten leaves out what is too much for one message, and says how much in the words of more.
func shorten(lines []string, more string) string {
	if len(lines) > 30 {
		lines = append(lines[:30], i18n.T(more, len(lines)-30))
	}
	return strings.Join(lines, "\n")
}

// tellMissed says in which chats to look for messages that never made it to Signal. They
// stay noted until that has arrived.
func (h *Hub) tellMissed(ctx context.Context) (done bool) {
	counts, err := h.Store.Missed(ctx)
	if err != nil {
		h.Log.Err(err).Msg("Failed to read the missed messages")
	}
	var lines []string
	for roomID, count := range counts {
		lines = append(lines, fmt.Sprintf("• %s: %d", h.chatName(ctx, roomID), count))
	}
	if len(lines) == 0 {
		return true
	}
	slices.Sort(lines)
	if err = h.Tell(ctx, i18n.T("⚠️ Some messages couldn't be delivered to Signal. Look in the original app for:")+"\n"+shorten(lines, i18n.N("and %d more chats"))); err != nil {
		return false
	}
	if err = h.Store.ForgetMissed(ctx, counts); err != nil {
		h.Log.Err(err).Msg("Failed to forget the missed messages")
	}
	return true
}

// tellCutOff lists what the owner did that was still on its way when the bridge stopped.
// Nobody knows how far that got.
func (h *Hub) tellCutOff(ctx context.Context) (done bool) {
	cutOff, err := h.Store.CutOff(ctx)
	if err != nil {
		h.Log.Err(err).Msg("Failed to read what was cut off")
	}
	if len(cutOff) == 0 {
		return true
	}
	var lines []string
	for _, one := range cutOff {
		lines = append(lines, fmt.Sprintf("• %s: %s, %s", h.chatName(ctx, one.Room), i18n.T(one.What), clock(time.UnixMilli(one.At), time.Now())))
	}
	err = h.Tell(ctx, i18n.T("⚠️ only-signal was stopped while this was on its way from you. Look in the original app whether it arrived, and do it again if not:")+"\n"+shorten(lines, i18n.N("and %d more")))
	if err != nil {
		return false
	}
	if err = h.Store.ForgetCutOff(ctx); err != nil {
		h.Log.Err(err).Msg("Failed to forget what was cut off")
	}
	return true
}

// canRetry is true for failures that pass by themselves.
func canRetry(err error) bool {
	if errors.Is(err, signalcli.ErrNotRunning) || errors.Is(err, signalcli.ErrInterrupted) || errors.Is(err, ErrNotSetUp) || errors.Is(err, ErrAway) {
		return true
	}
	var rpc *signalcli.RPCError
	return errors.As(err, &rpc) && (rpc.Code == signalcli.CodeIO || rpc.Code == signalcli.CodeRateLimit || rpc.Code == signalcli.CodeUntrusted)
}

// queue waits until the messages before this one in the same chat are done. The
// engine stops waiting for a message long before we stop trying, so without this a
// later one could overtake it. Waiting channel senders are served in order.
func (h *Hub) queue(ctx context.Context, room id.RoomID) (leave func(), err error) {
	h.mu.Lock()
	line := h.lines[room]
	if line == nil {
		if h.lines == nil {
			h.lines = map[id.RoomID]chan struct{}{}
		}
		line = make(chan struct{}, 1)
		h.lines[room] = line
	}
	h.mu.Unlock()
	ctx, cancel := h.patient(ctx)
	defer cancel()
	select {
	case line <- struct{}{}:
		return func() { <-line }, nil
	case <-ctx.Done():
		return nil, i18n.Errorf("earlier messages are still waiting: %w", ctx.Err())
	}
}

// sendToRoom delivers to a chat's group. Signal quietly accepts messages to a group
// the owner has left, so that case gets a new group instead of losing them.
func (h *Hub) sendToRoom(ctx context.Context, roomID id.RoomID, params map[string]any) (int64, error) {
	leave, err := h.queue(ctx, roomID)
	if err != nil {
		return 0, err
	}
	defer leave()
	before, replaced := "", false
	for {
		group, err := h.ensureGroup(ctx, roomID)
		if errors.Is(err, errReplaced) {
			continue
		} else if err != nil {
			return 0, err
		}
		if before != "" && group != before {
			for _, key := range []string{"editTimestamp", "quoteTimestamp", "quoteAuthor", "quoteMessage"} {
				delete(params, key) // these point at messages in the old group
			}
		}
		before, params["groupId"] = group, group
		ts, err := h.send(ctx, params)
		if errors.Is(err, errReplaced) {
			continue
		} else if !errors.Is(err, errNobody) {
			return ts, err
		}
		if replaced || h.invited(ctx, group) {
			return h.sendDirect(ctx, roomID, params)
		}
		if err = h.dropGroup(ctx, roomID, group); err != nil {
			return 0, err
		}
		replaced = true
	}
}

// change reacts to a message in a chat's group, or deletes it, after what came before.
func (h *Hub) change(ctx context.Context, roomID id.RoomID, method string, params map[string]any) error {
	leave, err := h.queue(ctx, roomID)
	if err != nil {
		return err
	}
	defer leave()
	if params["groupId"], err = h.ensureGroup(ctx, roomID); err != nil {
		return err
	}
	if _, err = h.persist(ctx, method, params); errors.Is(err, errNobody) || errors.Is(err, errReplaced) {
		return nil // the owner left the group, and the message with it
	}
	return err
}

// sendDirect is for when the owner still has to accept the group's invitation.
func (h *Hub) sendDirect(ctx context.Context, roomID id.RoomID, params map[string]any) (int64, error) {
	room, err := h.Store.Room(ctx, roomID)
	if err != nil || room == nil {
		return 0, errors.Join(errNobody, err)
	}
	_, owner := h.Identity()
	direct := map[string]any{"recipient": []string{owner}}
	for _, key := range []string{"attachments", "voiceNote"} {
		if params[key] != nil {
			direct[key] = params[key]
		}
	}
	// Their words are quoted, so nothing they write can pass for the bridge's own.
	direct["message"] = i18n.T("%s wrote (accept the group invitation to answer):\n%s", groupName(room), quoteLines(fmt.Sprint(params["message"])))
	return h.send(ctx, direct)
}

func quoteLines(text string) string {
	return "> " + strings.ReplaceAll(text, "\n", "\n> ")
}

// Warn tells the owner about a problem in their direct chat with the bot. Contacts
// can only ever post inside a chat's group, so a warning there could be faked.
// It never waits for Signal, which may be what is failing.
func (h *Hub) Warn(ctx context.Context, room *Room, text string) {
	go h.warn(ctx, room, text)
}

func (h *Hub) warn(ctx context.Context, room *Room, text string) (told bool) {
	about := i18n.T("a chat")
	if room != nil {
		about = groupName(room)
	}
	if err := h.Tell(context.WithoutCancel(ctx), "⚠️ "+about+"\n"+text); err != nil {
		h.Log.Err(err).Msg("Failed to warn the owner")
		return false
	}
	return true
}

// dropAttachments deletes what signal-cli downloaded for a message that goes
// nowhere, so strangers can't fill the disk.
func (h *Hub) dropAttachments(msg *signalcli.DataMessage) {
	if msg == nil {
		return
	}
	for _, att := range msg.Attachments {
		h.Media.Discard(IncomingURI(att.ID))
	}
}

// invited reports whether the owner has an unanswered invitation to the group.
func (h *Hub) invited(ctx context.Context, group string) bool {
	var groups []struct {
		Pending []struct {
			UUID string `json:"uuid"`
		} `json:"pendingMembers"`
	}
	if err := h.call(ctx, "listGroups", map[string]any{"groupId": []string{group}}, &groups); err != nil {
		return false
	}
	_, owner := h.Identity()
	for _, g := range groups {
		for _, p := range g.Pending {
			if p.UUID == owner {
				return true
			}
		}
	}
	return false
}

func (h *Hub) dropGroup(ctx context.Context, roomID id.RoomID, group string) error {
	defer h.lockRoom(roomID)()
	room, err := h.Store.Room(ctx, roomID)
	if err != nil || room == nil || room.GroupID != group {
		return err
	}
	room.GroupID = ""
	return h.Store.PutRoom(ctx, room)
}

// Tell sends the owner a direct message from the bot.
func (h *Hub) Tell(ctx context.Context, text string) error {
	_, owner := h.Identity()
	_, err := h.send(ctx, map[string]any{"recipient": []string{owner}, "message": text})
	return err
}

// Say posts a bot message into a bridged chat's Signal group. The other person
// does not see it.
func (h *Hub) Say(ctx context.Context, room *Room, text string) (id.EventID, error) {
	ts, err := h.sendToRoom(ctx, room.ID, map[string]any{"message": text})
	return MessageID(room.ID, ByBot, ts, 0), err
}

// Title is what to call the chat: the owner's name for it, or else the network's.
func (r *Room) Title() string {
	for _, name := range []string{r.Alias, r.Name} {
		if name = CleanName(name); name != "" {
			return name
		}
	}
	return i18n.T("Unnamed chat")
}

// Rename gives a chat the owner's own name, which the other side can't change or
// see. An empty name goes back to the one from the network.
func (h *Hub) Rename(ctx context.Context, roomID id.RoomID, alias string) error {
	return h.updateRoom(ctx, roomID, func(r *Room, params map[string]any) {
		before := groupName(r)
		r.Alias = CleanName(alias)
		if after := groupName(r); after != before {
			params["name"] = after
		}
	})
}

var errHidden = i18n.Error("this chat is hidden")

// Hide stops bringing a chat into Signal and leaves its group, until Unhide. Just
// leaving the group isn't enough, as the next message would make a new one.
func (h *Hub) Hide(ctx context.Context, roomID id.RoomID) error {
	group, err := h.setHidden(ctx, roomID, true)
	if err != nil || group == "" {
		return err
	}
	h.leaveGroup(ctx, group)
	return nil
}

// leaveGroup makes the owner the group's admin, as the last one can't just leave.
// If it fails, the bot only stays behind in a group that nothing is sent to.
func (h *Hub) leaveGroup(ctx context.Context, group string) {
	_, owner := h.Identity()
	if err := h.call(ctx, "quitGroup", map[string]any{"groupId": group, "delete": true, "admin": []string{owner}}, nil); err != nil {
		h.Log.Warn().Err(err).Msg("Failed to leave Signal group")
	}
}

func (h *Hub) Unhide(ctx context.Context, roomID id.RoomID) error {
	_, err := h.setHidden(ctx, roomID, false)
	return err
}

func (h *Hub) setHidden(ctx context.Context, roomID id.RoomID, hidden bool) (group string, err error) {
	defer h.lockRoom(roomID)()
	room, err := h.Store.Room(ctx, roomID)
	if err != nil || room == nil || room.Hidden == hidden {
		return "", err
	}
	group, room.GroupID, room.Hidden = room.GroupID, "", hidden
	return group, h.Store.PutRoom(ctx, room)
}

func groupName(r *Room) string {
	name := []rune(r.Title())
	if len(name) > 26 { // Signal allows 32 characters
		name = append(name[:25], '…')
	}
	return string(name) + " · " + Labels[r.Network]
}

// EnsureGroup makes sure the chat has a Signal group.
func (h *Hub) EnsureGroup(ctx context.Context, room id.RoomID) error {
	_, err := h.ensureGroup(ctx, room)
	return err
}

func (h *Hub) ensureGroup(ctx context.Context, roomID id.RoomID) (string, error) {
	defer h.lockRoom(roomID)()
	room, err := h.Store.Room(ctx, roomID)
	if err != nil {
		return "", err
	} else if room == nil {
		return "", i18n.Errorf("unknown chat %s", roomID)
	} else if room.Hidden {
		return "", errHidden
	} else if room.GroupID != "" {
		return room.GroupID, nil
	}
	params := map[string]any{
		"name":                     groupName(room),
		"setPermissionAddMember":   "only-admins",
		"setPermissionEditDetails": "only-admins",
	}
	if room.Expire > 0 {
		params["expiration"] = room.Expire
	}
	if path, err := h.Media.Path(id.ContentURIString(room.Avatar)); err == nil {
		params["avatar"] = path
	}
	var res struct {
		GroupID string `json:"groupId"`
	}
	waiting, cancel := h.patient(ctx)
	defer cancel()
	trying, done := context.WithTimeout(ctx, sendPatience)
	defer done()
	var account signalcli.Account
	var owner string
	for wait := time.Second; ; wait = min(2*wait, 2*time.Minute) {
		if h.isStopping() {
			return "", errStopping
		}
		account, owner = h.Identity() // may change while waiting
		params["members"] = []string{owner}
		if err = h.call(trying, "updateGroup", params, &res); !canRetry(err) {
			break
		}
		select {
		case <-waiting.Done():
		case <-time.After(wait):
			continue
		}
		break
	}
	if err == nil && res.GroupID == "" {
		err = i18n.Error("signal-cli returned no group ID")
	} else if err == nil && !h.unchanged(account, owner) {
		err = errReplaced
	}
	if err != nil {
		return "", i18n.Errorf("could not create the Signal group: %w", err)
	}
	room.GroupID = res.GroupID
	return room.GroupID, h.Store.PutRoom(ctx, room)
}

func (h *Hub) updateRoom(ctx context.Context, roomID id.RoomID, change func(r *Room, params map[string]any)) error {
	defer h.lockRoom(roomID)()
	room, err := h.Store.Room(ctx, roomID)
	if err != nil || room == nil {
		return err
	}
	params := map[string]any{}
	change(room, params)
	if len(params) > 0 && room.GroupID != "" {
		params["groupId"] = room.GroupID
		if err = h.call(ctx, "updateGroup", params, nil); err != nil {
			return err
		}
	}
	return h.Store.PutRoom(ctx, room)
}

// HandleEnvelope takes one incoming Signal message. Only the paired owner is
// listened to; anyone else who finds the bot's number is ignored.
func (h *Hub) HandleEnvelope(account string, env *signalcli.Envelope) {
	ctx := h.Log.WithContext(context.Background())
	self, owner := h.Identity()
	if env.SourceUUID == "" || account != "" && account != self.Number && account != self.ACI {
		return
	}
	if owner == "" {
		if env.DataMessage != nil && env.DataMessage.GroupInfo == nil && h.OnStranger != nil {
			h.OnStranger(ctx, env)
		}
		h.dropAttachments(env.DataMessage)
		return
	}
	if env.SourceUUID != owner {
		h.dropAttachments(env.DataMessage)
		if env.EditMessage != nil {
			h.dropAttachments(env.EditMessage.DataMessage)
		}
		return
	}
	msg := env.DataMessage
	if env.EditMessage != nil {
		msg = env.EditMessage.DataMessage
	}
	if msg == nil {
		return
	}
	if msg.GroupInfo == nil {
		if msg.Message != "" && env.EditMessage == nil && h.OnControl != nil {
			h.OnControl(ctx, strings.TrimSpace(msg.Message))
		}
		h.dropAttachments(msg)
		return
	}
	room, err := h.Store.RoomByGroup(ctx, msg.GroupInfo.GroupID)
	if err != nil {
		h.Log.Err(err).Msg("Failed to look up chat")
		h.dropAttachments(msg)
		return
	} else if room == nil {
		h.dropAttachments(msg)
		return
	}
	conn := h.Connector(room.Network)
	if conn == nil {
		h.refuse(ctx, room, msg, i18n.T("%s is switched off. Turn it on in the control panel.", Names[room.Network]))
		return
	}
	if msg.Timestamp == 0 {
		msg.Timestamp = env.Timestamp
	}
	if !h.takeLongText(msg) {
		h.refuse(ctx, room, msg, i18n.T("the text is long, and Signal only handed over the start of it. Send it again, or in two parts."))
		return
	}
	if env.EditMessage == nil && strings.HasPrefix(msg.Message, "/") && len(msg.Attachments) == 0 &&
		h.OnRoomCommand != nil && h.OnRoomCommand(ctx, room, strings.TrimSpace(msg.Message)) {
		return
	}
	if err := conn.failure(); err != nil {
		// The engine would take the message and never do anything with it.
		h.refuse(ctx, room, msg, i18n.T("this network could not be started (%s). Restarting only-signal may help.", i18n.Library(err.Error())))
		return
	}
	onlyMention := false
	if strings.Contains(msg.Message, mentionMark) {
		msg.Message = strings.TrimSpace(strings.ReplaceAll(msg.Message, mentionMark, ""))
		onlyMention = msg.Message == "" && len(msg.Attachments) == 0
	}
	if what := unsupported(msg); what != "" || onlyMention {
		if what == "" {
			what = i18n.T("mentions can't be sent from Signal. Write the name as text.")
		}
		h.refuse(ctx, room, msg, what)
		return
	}
	for _, att := range msg.Attachments {
		if !h.Media.Has(IncomingURI(att.ID)) {
			h.refuse(ctx, room, msg, i18n.T("Signal didn't hand over the file. Send it again."))
			return
		}
	}
	if len(msg.Contacts) > 0 {
		msg.Message = strings.TrimSpace(msg.Message + "\n" + contactText(msg.Contacts))
	}
	for _, evt := range h.toEvents(ctx, conn, room, env, msg) {
		conn.Deliver(ctx, evt)
	}
}

// refuse tells the owner that something they sent goes nowhere, and why.
func (h *Hub) refuse(ctx context.Context, room *Room, msg *signalcli.DataMessage, why string) {
	text := i18n.T("Not delivered: %s", why)
	if msg.Message != "" {
		text += "\n" + quoteLines(clip(msg.Message))
	}
	h.Warn(ctx, room, text)
	h.dropAttachments(msg)
}

// takeLongText takes out the file that a text of more than 2000 bytes comes in. The
// message itself has all of the text too, unless signal-cli couldn't fetch that file:
// then it only has the start, and the result is false.
func (h *Hub) takeLongText(msg *signalcli.DataMessage) (complete bool) {
	complete = true
	msg.Attachments = slices.DeleteFunc(msg.Attachments, func(att signalcli.Attachment) bool {
		if att.ContentType != "text/x-signal-plain" {
			return false
		}
		complete = complete && h.Media.Has(IncomingURI(att.ID))
		h.Media.Discard(IncomingURI(att.ID))
		return true
	})
	return complete
}

// mentionMark is where Signal puts an @mention in a text. Only you and the bot are in
// the group, so it can't mean anyone the other side knows, and they would see a box.
const mentionMark = "\ufffc"

// unsupported names things that would otherwise vanish, or arrive as something else.
func unsupported(msg *signalcli.DataMessage) string {
	switch {
	case msg.ViewOnce:
		return i18n.T("view-once files would stay visible on the other side. Send it as a normal file if that's fine.")
	case msg.Sticker != nil:
		return i18n.T("stickers can't be sent from Signal.")
	case len(msg.Contacts) > 0 && contactText(msg.Contacts) == "":
		return i18n.T("that contact card has no phone number in it. Send it as text.")
	case msg.PollCreate != nil:
		return i18n.T("polls can't be sent from Signal.")
	}
	return ""
}

// contactText writes contact cards as text, as the networks have no common format
// for them. It returns "" if one has no number, so that nothing is left out silently.
func contactText(contacts []signalcli.Contact) string {
	var cards []string
	for _, c := range contacts {
		var lines []string
		for _, name := range []string{c.Name.Given + " " + c.Name.Middle + " " + c.Name.Family, c.Name.Nickname, c.Organization} {
			if name = CleanName(name); name != "" {
				lines = append(lines, name)
				break
			}
		}
		numbers := 0
		for _, p := range c.Phone {
			if p.Value != "" {
				lines = append(lines, p.Value)
				numbers++
			}
		}
		if numbers == 0 {
			return ""
		}
		cards = append(cards, strings.Join(lines, "\n"))
	}
	return strings.Join(cards, "\n\n")
}

// sentParts lists the messages one Signal message was split into.
func (h *Hub) sentParts(ctx context.Context, conn *Connector, room *Room, ts int64) []id.EventID {
	parts := []id.EventID{MessageID(room.ID, ByOwner, ts, 0)}
	for n := 1; ; n++ {
		evt := MessageID(room.ID, ByOwner, ts, n)
		if !h.recent.has(evt) {
			if saved, err := conn.Bridge.DB.Message.GetPartByMXID(ctx, evt); err != nil || saved == nil {
				return parts
			}
		}
		parts = append(parts, evt)
	}
}

func (h *Hub) swapOwnReaction(ctx context.Context, target, reaction id.EventID) id.EventID {
	old, err := h.Store.SwapOwnReaction(ctx, target, reaction)
	if err != nil {
		h.Log.Err(err).Msg("Failed to remember a reaction")
	}
	return old
}

func (h *Hub) edited(ctx context.Context, author byte, original, now int64) {
	if err := h.Store.Edited(ctx, author, original, now); err != nil {
		h.Log.Err(err).Msg("Failed to remember an edit")
	}
}

// rememberText notes where a text went that was sent along with files, for when the
// owner edits it.
func (h *Hub) rememberText(ctx context.Context, ts int64, where TextPart) {
	if where == (TextPart{}) {
		return // a text by itself
	}
	if err := h.Store.SetTextPart(ctx, ts, where); err != nil {
		h.Log.Err(err).Msg("Failed to remember where a text went")
	}
}

func (h *Hub) author(uuid string) byte {
	if _, owner := h.Identity(); uuid == owner {
		return ByOwner
	}
	return ByBot
}

func (h *Hub) toEvents(ctx context.Context, conn *Connector, room *Room, env *signalcli.Envelope, msg *signalcli.DataMessage) []*event.Event {
	newEvent := func(typ event.Type, evtID id.EventID, content any) *event.Event {
		return &event.Event{
			ID: evtID, RoomID: room.ID, Sender: OwnerMXID, Type: typ, Timestamp: msg.Timestamp,
			Content: event.Content{Parsed: content, Raw: map[string]any{}},
		}
	}
	redact := func(targets ...id.EventID) (events []*event.Event) {
		for i, target := range targets {
			evt := newEvent(event.EventRedaction, MessageID(room.ID, ByOwner, msg.Timestamp, i), &event.RedactionEventContent{Redacts: target})
			evt.Redacts = target
			events = append(events, evt)
		}
		return events
	}
	switch {
	case msg.RemoteDelete != nil:
		ts := msg.RemoteDelete.TargetTimestamp
		if ts == 0 {
			ts = msg.RemoteDelete.Timestamp
		}
		return redact(h.sentParts(ctx, conn, room, h.Store.Original(ctx, ByOwner, ts))...)
	case msg.Reaction != nil:
		author := h.author(msg.Reaction.TargetAuthorUUID)
		ts := h.Store.Original(ctx, author, msg.Reaction.TargetSentTimestamp)
		reaction := ReactionID(room.ID, author, ts, ByOwner, msg.Reaction.Emoji)
		target := MessageID(room.ID, author, ts, 0)
		if msg.Reaction.IsRemove {
			h.swapOwnReaction(ctx, target, "")
			return redact(reaction)
		}
		// Signal shows one reaction per person, so a new one replaces the old one.
		// Networks that allow several have to be told.
		var events []*event.Event
		if old := h.swapOwnReaction(ctx, target, reaction); old == reaction {
			return nil
		} else if old != "" {
			events = redact(old)
		}
		content := &event.ReactionEventContent{}
		content.RelatesTo.SetAnnotation(target, msg.Reaction.Emoji)
		return append(events, newEvent(event.EventReaction, reaction, content))
	case env.EditMessage != nil:
		target := h.Store.Original(ctx, ByOwner, env.EditMessage.TargetSentTimestamp)
		h.edited(ctx, ByOwner, target, msg.Timestamp)
		where := h.Store.TextPart(ctx, target)
		edited := MessageID(room.ID, ByOwner, target, where.Part)
		h.recent.put(edited, msg.Message)
		text := &event.MessageEventContent{MsgType: event.MsgText, Body: msg.Message, Mentions: &event.Mentions{}}
		if where.MimeType != "" && room.Network == "whatsapp" {
			// WhatsApp only takes a new caption in the form of the file it belongs to. The
			// name only has to differ from the caption, or it counts as having none.
			text.MsgType, text.FileName, text.Info = where.MsgType, msg.Message+"_", &event.FileInfo{MimeType: where.MimeType}
		}
		content := &event.MessageEventContent{MsgType: event.MsgText, Body: "* " + msg.Message, NewContent: text, Mentions: &event.Mentions{}}
		content.RelatesTo = (&event.RelatesTo{}).SetReplace(edited)
		return []*event.Event{newEvent(event.EventMessage, MessageID(room.ID, ByOwner, msg.Timestamp, 0), content)}
	}

	var contents []*event.MessageEventContent
	for _, att := range msg.Attachments {
		contents = append(contents, conn.attachment(ctx, room, &att))
	}
	if msg.Message != "" {
		// Signal shows text and files as one message, so the text becomes the caption
		// where the network has captions, and its own message where it doesn't.
		if len(contents) > 0 && conn.allowsCaption(ctx, room, contents[0]) {
			contents[0].Body = msg.Message
			h.rememberText(ctx, msg.Timestamp, TextPart{MsgType: contents[0].MsgType, MimeType: contents[0].Info.MimeType})
		} else {
			contents = append(contents, &event.MessageEventContent{MsgType: event.MsgText, Body: msg.Message})
			h.rememberText(ctx, msg.Timestamp, TextPart{Part: len(contents) - 1})
		}
	}
	var events []*event.Event
	for i, content := range contents {
		content.Mentions = &event.Mentions{}
		if msg.Quote != nil && i == 0 {
			author := h.author(msg.Quote.AuthorUUID)
			content.RelatesTo = (&event.RelatesTo{}).SetReplyTo(MessageID(room.ID, author, h.Store.Original(ctx, author, msg.Quote.ID), 0))
		}
		evtID := MessageID(room.ID, ByOwner, msg.Timestamp, i)
		h.recent.put(evtID, content.Body)
		events = append(events, newEvent(event.EventMessage, evtID, content))
	}
	return events
}

// recent holds the text of recent messages in memory only. Signal wants the quoted
// text repeated in every reply; keeping it off the disk is worth losing that
// preview after a restart.
type recent struct {
	mu    sync.Mutex
	text  map[id.EventID]string
	order []id.EventID
}

func (r *recent) has(evt id.EventID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.text[evt]
	return ok
}

const recentLimit = 4000

func (r *recent) put(evt id.EventID, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.text == nil {
		r.text = map[id.EventID]string{}
	}
	if _, exists := r.text[evt]; !exists {
		r.order = append(r.order, evt)
	}
	r.text[evt] = clip(text)
	if len(r.order) > recentLimit {
		delete(r.text, r.order[0])
		r.order = r.order[1:]
	}
}

func clip(text string) string {
	if runes := []rune(text); len(runes) > 300 {
		return string(runes[:300]) + "…"
	}
	return text
}

func (r *recent) get(evt id.EventID) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if text := r.text[evt]; text != "" {
		return text
	}
	return "…"
}

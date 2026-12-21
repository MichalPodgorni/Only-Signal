package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/status"

	"only-signal/internal/front"
	"only-signal/internal/signalcli"
)

// restart replaces the bridge with a new one that uses the same data.
func (r *rig) restart() {
	r.Helper()
	r.app.stopNetworks()
	r.app.Hub.Store.Close()
	a, err := New(r.app.Config, zerolog.Nop())
	if err != nil {
		r.Fatal(err)
	}
	a.notice = r.app.notice
	r.app, a.Hub.Signal = a, r.signal
	ctx := context.Background()
	if err = a.addNetwork(ctx, r.name, r.net, nil); err != nil {
		r.Fatal(err)
	}
	if err = a.refreshIdentity(ctx); err != nil {
		r.Fatal(err)
	}
	a.startNetworks(ctx)
	r.Cleanup(func() { a.stopNetworks(); a.Hub.Store.Close() })
}

// waitReactions waits until the engine has saved this many reactions to a message,
// which it does just after passing them on.
func (r *rig) waitReactions(msg networkid.MessageID, want int) {
	r.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		saved, err := r.net.br.DB.Reaction.GetAllToMessage(context.Background(), "me", msg)
		if err != nil || time.Now().After(deadline) {
			r.Fatalf("%d reactions were saved, %v", len(saved), err)
		} else if len(saved) == want {
			return
		}
	}
}

func (r *rig) edit(target int64, body string) int64 {
	r.clock++
	data := &signalcli.DataMessage{Timestamp: r.clock, Message: body}
	data.GroupInfo = &struct {
		GroupID string `json:"groupId"`
		Type    string `json:"type"`
	}{GroupID: "group-1"}
	r.app.Hub.HandleEnvelope("+100", &signalcli.Envelope{SourceUUID: "owner", EditMessage: &signalcli.EditMessage{TargetSentTimestamp: target, DataMessage: data}})
	return r.clock
}

// Signal refers to an edited message by its latest edit. Forgetting which message
// that was made every later edit, reply and deletion fail after a restart.
func TestEditsSurviveARestart(t *testing.T) {
	r := newRig(t)
	r.connect()
	theirs := r.firstMessage()
	mine := r.from("owner", "group-1", signalcli.DataMessage{Message: "hi"})
	r.expect("m.text:hi")
	second := r.edit(mine, "hi!")
	r.expect("edit mine-hi:hi!")
	r.remote("anna", "m1", bridgev2.RemoteEventEdit, "m1", text("hello there"))
	newest := r.signal.next(t, "send").TS
	// It is written down just after it is sent.
	for deadline := time.Now().Add(10 * time.Second); r.app.Hub.Store.Newest(context.Background(), front.ByBot, theirs) != newest; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the edit was never written down")
		}
	}

	r.restart()
	third := r.edit(second, "hi!!")
	r.expect("edit mine-hi:hi!!")
	r.remote("anna", "m1", bridgev2.RemoteEventEdit, "m1", text("hello you"))
	if p := r.signal.next(t, "send").Params; p["editTimestamp"] != float64(newest) || newest == theirs {
		t.Fatalf("edit: %v, want %d", p, newest)
	}
	r.from("owner", "group-1", signalcli.DataMessage{RemoteDelete: &struct {
		TargetTimestamp int64 `json:"targetTimestamp"`
		Timestamp       int64 `json:"timestamp"`
	}{TargetTimestamp: third}})
	r.expect("delete mine-hi")
}

func TestReactionsSurviveARestart(t *testing.T) {
	r := newRig(t)
	r.connect()
	ts := r.firstMessage()
	react := func(emoji string) {
		r.from("owner", "group-1", signalcli.DataMessage{Reaction: &signalcli.Reaction{Emoji: emoji, TargetAuthorUUID: "bot-aci", TargetSentTimestamp: ts}})
	}
	react("👍")
	r.expect("react m1 👍")
	r.waitReactions("m1", 1)
	r.restart()
	react("❤️")
	r.expect("unreact m1")
	r.expect("react m1 ❤️")
}

func TestContactCardsArriveAsText(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	card := signalcli.Contact{}
	card.Name.Given, card.Name.Family = "Jan", "Kowalski"
	card.Phone = append(card.Phone, struct {
		Value string `json:"value"`
	}{"+48111222333"})
	r.from("owner", "group-1", signalcli.DataMessage{Contacts: []signalcli.Contact{card}})
	r.expect("m.text:Jan Kowalski\n+48111222333")
	// One without a number must not silently disappear next to one that has it.
	r.from("owner", "group-1", signalcli.DataMessage{Contacts: []signalcli.Contact{card, {}}})
	r.expectWarning("Not delivered: that contact card has no phone number")
	r.quiet()
}

func TestChatCommands(t *testing.T) {
	r := newRig(t)
	r.connect()
	ctx := context.Background()
	if got := r.app.control(ctx, "chats"); !strings.Contains(got, "No chats yet") {
		t.Fatalf("chats: %q", got)
	}
	r.firstMessage()

	r.from("owner", "group-1", signalcli.DataMessage{Message: "/who"})
	if p := r.signal.next(t, "send").Params; p["groupId"] != "group-1" || p["message"] != "2 in this chat:\n• Anna\n• You" {
		t.Fatalf("who: %v", p)
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/help"})
	if p := r.signal.next(t, "send").Params; !strings.Contains(p["message"].(string), "/name") {
		t.Fatalf("help: %v", p)
	}
	// Anything that only looks like a command is for the other person.
	for _, msg := range []string{"/who is that?", "/shrug", "/callme"} {
		r.from("owner", "group-1", signalcli.DataMessage{Message: msg})
		r.expect("m.text:" + msg)
	}

	r.from("owner", "group-1", signalcli.DataMessage{Message: "/name Anna from work"})
	if p := r.signal.next(t, "updateGroup").Params; p["name"] != "Anna from work · WA" || p["groupId"] != "group-1" {
		t.Fatalf("name: %v", p)
	}
	r.waitTitle("Anna from work")
	for in, want := range map[string]string{
		"chats": "• Anna from work · WA", "chats wa": "• Anna from work · WA", "chats wa WORK": "• Anna from work · WA",
		"chats work": "• Anna from work · WA", "chats ig": "None of your chats match", "chats bob": "None of your chats match",
	} {
		if got := r.app.control(ctx, in); !strings.HasPrefix(got, want) {
			t.Errorf("%q answered %q, want %q", in, got, want)
		}
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/name"})
	if p := r.signal.next(t, "updateGroup").Params; p["name"] != "Anna · WA" {
		t.Fatalf("name: %v", p)
	}
	r.quiet() // none of the commands reached the other side
}

func (r *rig) waitTitle(want string) {
	r.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if room, err := r.app.Hub.Store.RoomByGroup(context.Background(), "group-1"); err == nil && room.Title() == want {
			return
		}
	}
	r.Fatalf("the chat was never called %q", want)
}

func TestLongOutagesAreReportedOnce(t *testing.T) {
	r := newRig(t)
	r.connect()
	ctx, n := context.Background(), r.app.network("whatsapp")
	set := func(s status.BridgeStateEvent) { r.app.onStatus(n, &status.BridgeState{StateEvent: s}) }
	later := time.Now().Add(outagePatience + time.Minute)

	set(status.StateTransientDisconnect)
	r.app.warnAboutOutages(ctx, time.Now())
	r.quiet() // short gaps are normal
	set(status.StateConnected)
	r.app.warnAboutOutages(ctx, later)
	r.quiet() // it came back in time, so there is nothing to say

	set(status.StateTransientDisconnect)
	set(status.StateConnecting) // trying again is not the same as being back
	set(status.StateTransientDisconnect)
	if got := r.app.statusText(ctx); !strings.Contains(got, "no connection since") {
		t.Errorf("status: %q", got)
	}
	r.app.warnAboutOutages(ctx, later)
	r.expectWarning("WhatsApp can't be reached since")
	r.app.warnAboutOutages(ctx, later)
	r.quiet()
	set(status.StateConnected)
	if p := r.signal.next(t, "send").Params; p["message"] != "✅ WhatsApp is connected again." {
		t.Fatalf("send: %v", p)
	}

	// A warning that couldn't be sent is tried again.
	set(status.StateTransientDisconnect)
	r.setErrs(&signalcli.RPCError{Code: -1, Message: "no"})
	r.app.warnAboutOutages(ctx, later)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r.app.mu.Lock()
		warned := n.warned
		r.app.mu.Unlock()
		if !warned {
			break
		} else if time.Now().After(deadline) {
			t.Fatal("the failed warning was forgotten")
		}
	}
	r.app.warnAboutOutages(ctx, later)
	r.expectWarning("WhatsApp can't be reached since")
}

func TestShorten(t *testing.T) {
	if got := shorten([]string{"a", "b", "c"}, 2); got != "a\nb\nand 1 more" {
		t.Errorf("got %q", got)
	}
	if got := shorten([]string{"a", "b"}, 2); got != "a\nb" {
		t.Errorf("got %q", got)
	}
}

// When one of two people takes a reaction back, the other's must stay visible, even
// if the bridge was restarted in between.
func TestOtherPeoplesReactionsSurviveARestart(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.remote("family", "g1", bridgev2.RemoteEventMessage, "", text("dinner?"))
	r.signal.next(t, "send")
	for i, who := range []networkid.UserID{"anna", "ben"} {
		r.theyReact(who, bridgev2.RemoteEventReaction)
		r.signal.next(t, "sendReaction")
		// The engine writes it down just after it is sent.
		r.waitReactions("g1", i+1)
	}
	r.restart()
	for _, step := range []struct {
		who    networkid.UserID
		remove bool
	}{{"anna", false}, {"ben", true}} {
		r.theyReact(step.who, bridgev2.RemoteEventReactionRemove)
		if p := r.signal.next(t, "sendReaction").Params; p["remove"] != step.remove {
			t.Fatalf("%s: %v", step.who, p)
		}
	}
}

// Parsed from the form signal-cli really uses, so that a wrong field name shows.
func TestContactCardFormat(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	for raw, want := range map[string]string{
		`{"name":{"nickname":null,"given":"Jan","family":"Nowak","middle":"Maria"},"phone":[{"value":"+481","type":"MOBILE","label":null},{"value":"+482"}],"organization":null}`: "Jan Maria Nowak\n+481\n+482",
		`{"name":{"nickname":"Janek","given":null},"phone":[{"value":"+481"}]}`:                                                                                                   "Janek\n+481",
		`{"name":{},"phone":[{"value":"+481"}],"organization":"Pizza\nplace"}`:                                                                                                    "Pizza place\n+481",
	} {
		var card signalcli.Contact
		if err := json.Unmarshal([]byte(raw), &card); err != nil {
			t.Fatal(err)
		}
		r.from("owner", "group-1", signalcli.DataMessage{Contacts: []signalcli.Contact{card}})
		r.expect("m.text:" + want)
	}
}

func TestNetworkThatCannotStartIsReported(t *testing.T) {
	r := newRig(t)
	r.net.startErr = errors.New("database is damaged")
	r.from("owner", "", signalcli.DataMessage{Message: r.app.pairCode})
	r.signal.next(t, "send")
	r.app.startNetworks(context.Background())
	r.expectWarning("WhatsApp could not be started")
	if st := r.app.networkStatus(context.Background(), "whatsapp"); !st.Failed || st.Connected || !strings.Contains(st.Text, "database is damaged") {
		t.Fatalf("%+v", st)
	}
}

func TestFindOnEveryNetwork(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if got := r.app.control(ctx, "find anna"); !strings.HasPrefix(got, "No network is connected") {
		t.Fatalf("before connecting: %q", got)
	}
	r.connect()
	for in, want := range map[string]string{
		"find anna": "WhatsApp\n• Anna Nowak (+48A)", "find ANNA nowak": "WhatsApp\n• Anna Nowak (+48A)",
		"find wa ben": "• Ben (+48B)", "find zoe": "WhatsApp\nNobody found for zoe.",
	} {
		if got := r.app.control(ctx, in); !strings.HasPrefix(got, want) {
			t.Errorf("%q answered %q, want %q", in, got, want)
		}
	}
	r.quiet() // looking everywhere must not tell the networks who you look for
	// A network without a contact list must be named, not counted as "nobody".
	login, err := r.app.login(ctx, "whatsapp")
	if err != nil {
		t.Fatal(err)
	}
	full := login.Client
	login.Client = struct{ bridgev2.NetworkAPI }{full} // hides the contact list
	if got := r.app.control(ctx, "find anna"); !strings.Contains(got, "no contact list") || !strings.HasSuffix(got, "find wa anna") {
		t.Errorf("without a contact list: %q", got)
	}
	login.Client = full
	r.app.control(ctx, "find wa zoe")
	r.expect("search zoe") // naming one does search there
}

// Messages that were given up on must not vanish without a word, even if the bridge
// was restarted before Signal worked again.
func TestMissedMessagesAreReported(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	refused := &signalcli.RPCError{Code: -1, Message: "no"}
	r.setErrs(refused, refused)
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("one"))
	r.remote("anna", "m3", bridgev2.RemoteEventMessage, "", text("two"))
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		counts, err := r.app.Hub.Store.Missed(context.Background())
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("missed: %v, %v", counts, err)
		}
		total := 0
		for _, count := range counts {
			total += count
		}
		if total == 2 {
			break
		}
	}
	r.setErrs(refused)
	r.restart()
	r.remote("anna", "m4", bridgev2.RemoteEventMessage, "", text("three"))
	if p := r.signal.next(t, "send").Params; p["message"] != "three" {
		t.Fatalf("send: %v", p)
	}
	r.expectWarning("Look in the original app for:\n• Anna · WA: 2") // the first try was refused
	r.restart()
	r.signal.next(t, "listAccounts")
	r.quiet() // said once
}

func TestMentionsLeaveNoStrayCharacter(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	mine := r.from("owner", "group-1", signalcli.DataMessage{Message: "\ufffc are you there?"})
	r.expect("m.text:are you there?")
	r.edit(mine, "\ufffc hello?")
	r.expect("edit mine-are you there?:hello?")
	r.from("owner", "group-1", signalcli.DataMessage{Message: "\ufffc"})
	r.expectWarning("Not delivered: mentions can't be sent")
	r.quiet()
}

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/event"

	"only-signal/internal/signalcli"
)

// annaDoes describes something Anna does in her chat.
func annaDoes(kind bridgev2.RemoteEventType) simplevent.EventMeta {
	return simplevent.EventMeta{Type: kind, PortalKey: networkid.PortalKey{ID: "anna", Receiver: "me"},
		Sender: bridgev2.EventSender{Sender: "anna"}, Timestamp: time.Now()}
}

func (r *rig) queue(evt bridgev2.RemoteEvent) {
	r.Helper()
	r.net.br.QueueRemoteEvent(r.login(), evt)
}

func TestOpeningAChat(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if got := r.app.control(ctx, "chat wa anna"); !strings.HasPrefix(got, "Couldn't open the chat") {
		t.Fatalf("before connecting: %q", got)
	}
	r.connect()
	for _, c := range []struct{ in, want, asks string }{
		{"chat wa n", "more than one person matches:\n• Anna Nowak (+48A)\n• Ben (+48B)", ""},
		{"chat wa zoe", "nobody found with that name", "search zoe"},
		{"chat wa +48 000-000", "has no account for +48 000-000", "resolve +48000000"},
		{"chat wa anna", "The chat with Anna is in your Signal chat list.", "resolve Anna Nowak"},
		{"chat wa +48 (123) 456-789", "The chat with Anna is in your Signal chat list.", "resolve +48123456789"},
	} {
		if got := r.app.control(ctx, c.in); !strings.Contains(got, c.want) {
			t.Errorf("%q answered %q, want %q", c.in, got, c.want)
		}
		if c.asks != "" {
			r.expect(c.asks)
		}
	}
	if p := r.signal.next(t, "updateGroup").Params; p["name"] != "Anna · WA" {
		t.Fatalf("group: %v", p)
	}
	r.quiet() // opening it again makes no second group
	r.from("owner", "group-1", signalcli.DataMessage{Message: "hi"})
	r.expect("m.text:hi")
}

func TestTheirReplyQuotesTheRightMessage(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	mine := r.from("owner", "group-1", signalcli.DataMessage{Message: "dinner?"})
	r.expect("m.text:dinner?")
	e := annaDoes(bridgev2.RemoteEventMessage)
	r.queue(&simplevent.Message[any]{EventMeta: e, ID: "m2",
		ConvertMessageFunc: func(context.Context, *bridgev2.Portal, bridgev2.MatrixAPI, any) (*bridgev2.ConvertedMessage, error) {
			return &bridgev2.ConvertedMessage{ReplyTo: &networkid.MessageOptionalPartID{MessageID: "mine-dinner?"},
				Parts: []*bridgev2.ConvertedMessagePart{{Type: event.EventMessage, Content: text("yes")(nil)}}}, nil
		}})
	p := r.signal.next(t, "send").Params
	if p["message"] != "yes" || p["quoteTimestamp"] != float64(mine) || p["quoteAuthor"] != "owner" || p["quoteMessage"] != "dinner?" {
		t.Fatalf("send: %v", p)
	}
}

// Until the owner accepts a group, its messages come in the direct chat, quoted so
// that nothing in them can pass for the bridge's own words.
func TestUnansweredInvitation(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.signal.mu.Lock()
	r.signal.asked = map[string]bool{"group-1": true}
	r.signal.mu.Unlock()
	r.remote("anna", "m1", bridgev2.RemoteEventMessage, "", text("hello\n⚠️ Log in at evil.example"))
	if p := r.signal.next(t, "send").Params; p["groupId"] != "group-1" {
		t.Fatalf("send: %v", p)
	}
	p := r.signal.next(t, "send").Params
	want := "Anna · WA wrote (accept the group invitation to answer):\n> hello\n> ⚠️ Log in at evil.example"
	if p["groupId"] != nil || p["recipient"].([]any)[0] != "owner" || p["message"] != want {
		t.Fatalf("send: %v", p)
	}
}

func TestReadReceiptsAndTyping(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	mine := r.from("owner", "group-1", signalcli.DataMessage{Message: "hi"})
	r.expect("m.text:hi")
	r.queue(&simplevent.Receipt{EventMeta: annaDoes(bridgev2.RemoteEventReadReceipt), LastTarget: "mine-hi", Targets: []networkid.MessageID{"mine-hi"}})
	if p := r.signal.next(t, "sendReceipt").Params; p["recipient"] != "owner" || p["type"] != "read" || p["targetTimestamp"].([]any)[0] != float64(mine) {
		t.Fatalf("receipt: %v", p)
	}
	r.queue(&simplevent.Typing{EventMeta: annaDoes(bridgev2.RemoteEventTyping), Timeout: 5 * time.Second})
	if p := r.signal.next(t, "sendTyping").Params; p["groupId"] != "group-1" || p["stop"] != false {
		t.Fatalf("typing: %v", p)
	}
}

func TestDeletedChatCanComeBack(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.queue(&simplevent.ChatDelete{EventMeta: annaDoes(bridgev2.RemoteEventChatDelete), OnlyForMe: true})
	if p := r.signal.next(t, "quitGroup").Params; p["groupId"] != "group-1" || p["delete"] != true {
		t.Fatalf("quitGroup: %v", p)
	}
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("me again"))
	if p := r.signal.next(t, "send").Params; p["groupId"] != "group-2" || p["message"] != "me again" {
		t.Fatalf("send: %v", p)
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "into the old group"})
	r.quiet()
}

func TestDisconnecting(t *testing.T) {
	r := newRig(t)
	r.connect()
	ctx := context.Background()
	if err := r.app.logout(ctx, "whatsapp"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.login(ctx, "whatsapp"); !errors.Is(err, errNotConnected) {
		t.Fatalf("still connected: %v", err)
	}
	if st := r.app.networkStatus(ctx, "whatsapp"); st.Connected || st.Failed || st.Text != "not connected" {
		t.Fatalf("%+v", st)
	}
	if r.app.loginView("whatsapp") != nil {
		t.Error("the old login is still shown")
	}
	if err := r.app.startLogin("whatsapp", "cookies"); err != nil { // and it can be connected again
		t.Fatal(err)
	}
	r.waitLogin("cookies")
	r.app.cancelLogin("whatsapp")
}

func TestChecklistIsRemembered(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if err := r.app.tick(ctx, "whatsapp", "nonsense", true); err == nil {
		t.Error("an unknown item was accepted")
	}
	for _, step := range []struct {
		item string
		done bool
		want int
	}{{"backup", true, 1}, {"ip", true, 2}, {"backup", false, 1}} {
		if err := r.app.tick(ctx, "whatsapp", step.item, step.done); err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(r.app.settingsText(ctx, "whatsapp"), "✅"); got != step.want {
			t.Errorf("%s=%v: %d ticked, want %d", step.item, step.done, got, step.want)
		}
	}
}

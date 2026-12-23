package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"

	"only-signal/internal/signalcli"
)

func (r *rig) remembered(ids ...networkid.MessageID) (found []networkid.MessageID) {
	r.Helper()
	for _, id := range ids {
		msg, err := r.net.br.DB.Message.GetFirstPartByID(context.Background(), "me", id)
		if err != nil {
			r.Fatal(err)
		}
		if msg != nil {
			found = append(found, id)
		}
	}
	return found
}

func TestOldMessagesAreForgotten(t *testing.T) {
	r := newRigOn(t, "messenger")
	r.connect()
	file := r.settings("networks: [messenger]\nkeep_messages_days: 0 # mine\n")
	r.app.Config.KeepMessagesDays = 0
	ctx := context.Background()
	send := func(chat string, id networkid.MessageID) int64 {
		r.remote(chat, id, bridgev2.RemoteEventMessage, "", text(string(id)))
		return r.signal.next(t, "send").TS
	}
	oldest := send("anna", "a1")
	send("anna", "a2")
	send("anna", "a3")
	send("ben", "b1")
	r.net.br.QueueRemoteEvent(r.login(), &simplevent.Reaction{
		EventMeta: simplevent.EventMeta{Type: bridgev2.RemoteEventReaction, PortalKey: networkid.PortalKey{ID: "anna", Receiver: "me"},
			Sender: bridgev2.EventSender{Sender: "anna"}, Timestamp: time.Now()},
		TargetMessage: "a1", Emoji: "👍",
	})
	r.waitReactions("a1", 1)
	age := func(id networkid.MessageID, days int) {
		if _, err := r.net.br.DB.Exec(ctx, `UPDATE message SET timestamp = $1 WHERE id = $2`, time.Now().Add(-time.Duration(days)*day).UnixNano(), id); err != nil {
			t.Fatal(err)
		}
	}
	age("a1", 40)
	age("a2", 20)
	age("a3", 10)
	age("b1", 300) // the only one in its chat
	all := []networkid.MessageID{"a1", "a2", "a3", "b1"}
	check := func(want ...networkid.MessageID) {
		t.Helper()
		if got := r.remembered(all...); !slices.Equal(got, want) {
			t.Fatalf("remembers %v, want %v", got, want)
		}
	}

	r.app.forgetOld(ctx, time.Now())
	check(all...) // 0 is forever

	for _, wrong := range []string{"", "x", "-1", "3", "99999"} {
		if problem := r.panel("POST", "/api/keep", map[string]string{"days": wrong}, nil); !strings.Contains(problem, "keep_messages_days") {
			t.Errorf("%q: got %q", wrong, problem)
		}
	}
	check(all...)

	if problem := r.panel("POST", "/api/keep", map[string]string{"days": "30"}, nil); problem != "" {
		t.Fatal(problem)
	}
	check("a2", "a3", "b1")
	r.waitReactions("a1", 0)
	if got := r.state().KeepDays; got != 30 || file() != "networks: [messenger]\nkeep_messages_days: 30 # mine\n" {
		t.Errorf("%d\n%s", got, file())
	}

	// A reply to a forgotten message still arrives.
	r.from("owner", "group-1", signalcli.DataMessage{Message: "about that", Quote: &signalcli.Quote{ID: oldest, AuthorUUID: "bot-aci"}})
	select {
	case got := <-r.net.seen:
		if !strings.Contains(got, "about that") {
			t.Errorf("got %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("the reply got lost")
	}

	// Catching up goes on from the newest message, even if that is very old.
	now := time.Now().Add(time.Second)
	r.net.missed = map[networkid.PortalID][]oldMessage{"ben": {{"b1", now.Add(-300 * day), "b1"}, {"b2", now, "back again"}}}
	r.resync("ben")
	if p := r.signal.next(t, "send").Params; p["message"] != "back again" {
		t.Errorf("send: %v", p)
	}
}

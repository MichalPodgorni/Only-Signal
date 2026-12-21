package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"only-signal/internal/signalcli"
)

// Messages must arrive in the order they were written, also when Signal drops out in
// the middle and one of them has to be tried again while others wait behind it.
func TestOrderIsKeptThroughAnInterruption(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.setErrs(signalcli.ErrInterrupted, signalcli.ErrNotRunning)
	const count = 30
	for i := range count {
		body := fmt.Sprintf("message %d", i)
		r.remote("anna", networkid.MessageID(body), bridgev2.RemoteEventMessage, "", text(body))
	}
	for i := range count {
		if p := r.signal.next(t, "send").Params; p["message"] != fmt.Sprintf("message %d", i) {
			t.Fatalf("place %d has %q", i, p["message"])
		}
	}
	r.quiet() // and none of them twice
}

// After five minutes the engine stops waiting for a message and starts the next one,
// while the first is still being tried. The later one must not overtake it, and
// other chats must not be held up.
func TestLaterMessagesDontOvertake(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.remote("family", "g1", bridgev2.RemoteEventMessage, "", text("hello"))
	r.signal.next(t, "send")
	ctx := context.Background()
	room := func(chat networkid.PortalID) id.RoomID {
		portal, err := r.net.br.GetPortalByKey(ctx, networkid.PortalKey{ID: chat, Receiver: "me"})
		if err != nil {
			t.Fatal(err)
		}
		return portal.MXID
	}
	anna, family := room("anna"), room("family")
	done := make(chan error, 3)
	send := func(to id.RoomID, body string) {
		go func() {
			_, err := r.net.br.Matrix.GhostIntent("anna").SendMessage(ctx, to, event.EventMessage,
				&event.Content{Parsed: &event.MessageEventContent{MsgType: event.MsgText, Body: body}}, nil)
			done <- err
		}()
	}
	r.setErrs(signalcli.ErrInterrupted)
	send(anna, "first")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		r.signal.mu.Lock()
		left := len(r.signal.errs)
		r.signal.mu.Unlock()
		if left == 0 {
			break // it has failed once and is waiting to be tried again
		} else if time.Now().After(deadline) {
			t.Fatal("the first message was never tried")
		}
	}
	send(anna, "second")
	send(family, "elsewhere")
	for _, want := range []string{"Anna\nelsewhere", "first", "second"} {
		if p := r.signal.next(t, "send").Params; p["message"] != want {
			t.Fatalf("got %q, want %q", p["message"], want)
		}
	}
	for range 3 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

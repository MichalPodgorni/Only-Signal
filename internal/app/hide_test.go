package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/simplevent"

	"only-signal/internal/signalcli"
)

// nothingShown allows the bridge to ask Signal things, but not to change or send any.
func (r *rig) nothingShown() {
	r.Helper()
	for timeout := time.After(300 * time.Millisecond); ; {
		select {
		case call := <-r.signal.calls:
			if !strings.HasPrefix(call.Method, "list") {
				r.Fatalf("Signal unexpectedly asked to %s %v", call.Method, call.Params)
			}
		case <-timeout:
			return
		}
	}
}

func TestHidingAChat(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	ctx := context.Background()
	answers := func(in, want string) {
		t.Helper()
		if got := r.app.control(ctx, in); !strings.Contains(got, want) {
			t.Errorf("%q answered %q, want %q", in, got, want)
		}
	}
	answers("show", "No chat is hidden")
	hide := func(group string) {
		t.Helper()
		r.from("owner", group, signalcli.DataMessage{Message: "/hide"})
		if p := r.signal.next(t, "quitGroup").Params; p["groupId"] != group || p["admin"].([]any)[0] != "owner" {
			t.Fatalf("quitGroup: %v", p)
		}
		if p := r.signal.next(t, "send").Params; p["groupId"] != nil || !strings.Contains(p["message"].(string), "show Anna") {
			t.Fatalf("send: %v", p)
		}
	}
	hide("group-1")
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("are you there?"))
	r.queue(&simplevent.Reaction{EventMeta: annaDoes(bridgev2.RemoteEventReaction), TargetMessage: "m1", Emoji: "👍"}) // an old message must not bring the group back either
	r.nothingShown()
	r.restart()
	r.remote("anna", "m3", bridgev2.RemoteEventMessage, "", text("hello?"))
	r.nothingShown()
	answers("chats", "1 hidden")
	answers("show", "• Anna · WA")
	answers("show bob", "No hidden chat matches")
	answers("show fb anna", "No hidden chat matches")
	answers("show wa anna", "Back in your Signal chat list:\n• Anna · WA")
	if p := r.signal.next(t, "updateGroup").Params; p["name"] != "Anna · WA" {
		t.Fatalf("updateGroup: %v", p)
	}
	r.remote("anna", "m4", bridgev2.RemoteEventMessage, "", text("finally"))
	if p := r.signal.next(t, "send").Params; p["groupId"] != "group-2" || p["message"] != "finally" {
		t.Fatalf("send: %v", p)
	}
	r.nothingShown() // nothing about missed messages
	// Opening the chat brings it back as well.
	hide("group-2")
	answers("chat wa anna", "is in your Signal chat list")
	if room, err := r.app.Hub.Store.HiddenRooms(ctx); err != nil || len(room) != 0 {
		t.Errorf("still hidden: %v, %v", room, err)
	}
}

// A message that is still being tried when the chat is hidden must not undo it.
func TestHidingWhileAMessageWaits(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.signal.mu.Lock()
	r.signal.left = map[string]bool{"group-1": true} // so that it wants a new group
	r.signal.mu.Unlock()
	r.setErrs(signalcli.ErrInterrupted)
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("wait for me"))
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		r.signal.mu.Lock()
		left := len(r.signal.errs)
		r.signal.mu.Unlock()
		if left == 0 {
			break
		} else if time.Now().After(deadline) {
			t.Fatal("it was never tried")
		}
	}
	rooms, err := r.app.Hub.Store.OpenRooms(context.Background())
	if err != nil || len(rooms) != 1 {
		t.Fatal(rooms, err)
	}
	if err := r.app.Hub.Hide(context.Background(), rooms[0].ID); err != nil {
		t.Fatal(err)
	}
	r.signal.next(t, "quitGroup")
	r.signal.next(t, "send") // the one that was under way; nobody gets it
	r.nothingShown()
	if missed, err := r.app.Hub.Store.Missed(context.Background()); err != nil || len(missed) != 0 {
		t.Errorf("reported as missed: %v, %v", missed, err)
	}
}

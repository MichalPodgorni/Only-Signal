package app

import (
	"context"
	"testing"

	"maunium.net/go/mautrix/bridgev2"

	"only-signal/internal/signalcli"
)

// unreachable makes everything that is sent fail, until reachable. Each try is told.
func (r *rig) unreachable() (tried <-chan struct{}) {
	tries := make(chan struct{}, 1)
	r.signal.set(func(f *fakeSignal) {
		f.hook = func(method string, _ map[string]any) error {
			if method != "send" {
				return nil
			}
			select {
			case tries <- struct{}{}:
			default:
			}
			return &signalcli.RPCError{Code: signalcli.CodeIO, Message: "no route to host"}
		}
	})
	return tries
}

func (r *rig) reachable() { r.signal.set(func(f *fakeSignal) { f.hook = nil }) }

// sent waits for a message and returns how it was sent.
func (r *rig) sent(message string) map[string]any {
	r.Helper()
	for {
		if p := r.signal.next(r.T, "send").Params; p["message"] == message {
			return p
		}
	}
}

// What waits for Signal while the bot gets a new owner is for them. The one before must
// not get it.
func TestWaitingMessageGoesToTheNewOwner(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	tried := r.unreachable()
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("are you there?"))
	<-tried
	if err := r.app.unpair(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.reachable()
	r.from("second", "", signalcli.DataMessage{Message: r.app.pairCode})
	if p := r.sent("are you there?"); p["groupId"] != "group-2" {
		t.Fatalf("sent to %v, want the new owner's group", p["groupId"])
	}
}

// A new bot account isn't in any of the groups.
func TestWaitingMessageGoesToTheNewAccountsGroup(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	tried := r.unreachable()
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("are you there?"))
	<-tried
	r.signal.set(func(f *fakeSignal) { f.number = "+200" })
	if err := r.app.refreshIdentity(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.reachable()
	if p := r.sent("are you there?"); p["account"] != "+200" || p["groupId"] != "group-2" {
		t.Fatalf("sent by %v to %v", p["account"], p["groupId"])
	}
}

// If the computer goes off in the middle of it, the next owner must not get connected to
// the groups of the one before.
func TestPowerCutWhileUnpairing(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	asked := false
	r.signal.set(func(f *fakeSignal) {
		f.hook = func(method string, _ map[string]any) error {
			if method == "updateAccount" {
				asked = true
				store := r.afterPowerCut()
				defer store.Close()
				if rooms, err := store.OpenRooms(context.Background()); err != nil || len(rooms) != 0 {
					t.Errorf("%d chats still have the old owner's group, %v", len(rooms), err)
				}
			}
			return nil
		}
	})
	if err := r.app.unpair(context.Background()); err != nil || !asked {
		t.Fatal(err, asked)
	}
}

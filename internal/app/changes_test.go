package app

import (
	"context"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/bridgev2/status"
	"maunium.net/go/mautrix/event"

	"only-signal/internal/signalcli"
)

func (r *rig) chatChanges(chat networkid.PortalID, info *bridgev2.ChatInfo) {
	r.Helper()
	meta := annaDoes(bridgev2.RemoteEventChatInfoChange)
	meta.PortalKey.ID = chat
	r.queue(&simplevent.ChatInfoChange{EventMeta: meta, ChatInfoChange: &bridgev2.ChatInfoChange{ChatInfo: info}})
}

// The other side can rename a chat, but not override the owner's own name for it.
func TestRenamingOnTheOtherSide(t *testing.T) {
	r := newRig(t)
	r.connect()
	// A group, as the engine itself has a data race when a direct chat is renamed.
	r.remote("family", "g1", bridgev2.RemoteEventMessage, "", text("dinner?"))
	r.signal.next(t, "send")
	rename := func(name string) { r.chatChanges("family", &bridgev2.ChatInfo{Name: &name}) }
	rename("Cousins")
	if p := r.signal.next(t, "updateGroup").Params; p["name"] != "Cousins · WA" || p["groupId"] != "group-1" {
		t.Fatalf("updateGroup: %v", p)
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/name Home"})
	if p := r.signal.next(t, "updateGroup").Params; p["name"] != "Home · WA" {
		t.Fatalf("updateGroup: %v", p)
	}
	r.waitTitle("Home")
	rename("The Nowaks")
	r.quiet()
	r.waitTitle("Home")
	// Undoing the own name shows the newest one from the network, not an old one.
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/name"})
	if p := r.signal.next(t, "updateGroup").Params; p["name"] != "The Nowaks · WA" {
		t.Fatalf("updateGroup: %v", p)
	}
}

func TestDisappearingMessagesFollowTheChat(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	for _, c := range []struct {
		set  database.DisappearingSetting
		want float64
	}{
		{database.DisappearingSetting{Type: event.DisappearingTypeAfterSend, Timer: 24 * time.Hour}, 86400},
		{database.DisappearingSetting{}, 0},
	} {
		r.chatChanges("anna", &bridgev2.ChatInfo{Disappear: &c.set})
		for {
			p := r.signal.next(t, "updateGroup").Params
			if got, ok := p["expiration"]; ok {
				if got != c.want {
					t.Fatalf("updateGroup: %v, want %v", p, c.want)
				}
				break
			}
		}
	}
}

// Waiting for networks at the start must end as soon as they are there, and must not
// go on for ever when one isn't.
func TestAwaitConnections(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	start := time.Now()
	r.app.awaitConnections(ctx, 5*time.Second) // nothing connected yet, so nothing to wait for
	r.connect()
	r.app.awaitConnections(ctx, 5*time.Second)
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("waited %s for nothing", took)
	}
	n := r.app.network("whatsapp")
	r.app.mu.Lock()
	n.state = ""
	r.app.mu.Unlock()
	start = time.Now()
	r.app.awaitConnections(ctx, 300*time.Millisecond)
	if took := time.Since(start); took < 300*time.Millisecond || took > 4*time.Second {
		t.Fatalf("gave up after %s", took)
	}
}

// When a network logs the owner out, the panel must offer to connect it again, and
// that must work without disconnecting first.
func TestConnectingAgainAfterBeingLoggedOut(t *testing.T) {
	r := newRig(t)
	r.connect()
	ctx := context.Background()
	login, err := r.app.login(ctx, "whatsapp")
	if err != nil {
		t.Fatal(err)
	}
	wait := func(what string, ok func(netStatus) bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if st := r.app.networkStatus(ctx, "whatsapp"); ok(st) {
				return
			} else if time.Now().After(deadline) {
				t.Fatalf("%s: %+v", what, st)
			}
		}
	}
	// Through the engine, as it leaves out a state that it thinks is already known.
	login.BridgeState.Send(status.BridgeState{StateEvent: status.StateTransientDisconnect})
	wait("offline", func(st netStatus) bool { return st.Problem && !st.Relogin && !st.Connected })
	login.BridgeState.Send(status.BridgeState{StateEvent: status.StateBadCredentials})
	r.expectWarning("WhatsApp has disconnected this bridge")
	wait("logged out", func(st netStatus) bool { return st.Problem && st.Relogin && !st.Connected })
	if err := r.app.startLogin("whatsapp", "cookies"); err != nil {
		t.Fatal(err)
	}
	r.waitLogin("cookies")
	if err := r.app.submitLogin("whatsapp", map[string]string{"pasted": "c_user=42; xs=secret%3A1"}); err != nil {
		t.Fatal(err)
	}
	r.waitLogin("done")
	wait("connected again", func(st netStatus) bool { return st.Connected && !st.Problem && !st.Relogin })
	r.remote("anna", "m1", bridgev2.RemoteEventMessage, "", text("welcome back"))
	if p := r.signal.next(t, "send").Params; p["message"] != "welcome back" {
		t.Fatalf("send: %v", p)
	}
}

// Whoever disconnects a network that is down must not hear about the outage later.
func TestNoOutageWarningAfterDisconnecting(t *testing.T) {
	r := newRig(t)
	r.connect()
	ctx := context.Background()
	login, err := r.app.login(ctx, "whatsapp")
	if err != nil {
		t.Fatal(err)
	}
	login.BridgeState.Send(status.BridgeState{StateEvent: status.StateTransientDisconnect})
	for deadline := time.Now().Add(10 * time.Second); !r.app.networkStatus(ctx, "whatsapp").Problem; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the outage was never noticed")
		}
	}
	if err := r.app.logout(ctx, "whatsapp"); err != nil {
		t.Fatal(err)
	}
	r.app.warnAboutOutages(ctx, time.Now().Add(time.Hour))
	r.quiet()
}

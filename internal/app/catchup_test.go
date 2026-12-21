package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/event"

	"only-signal/internal/signalcli"
)

// resync is what networks send for each chat after connecting again.
func (r *rig) resync(chat string) {
	r.Helper()
	r.net.br.QueueRemoteEvent(r.login(), &simplevent.ChatResync{
		EventMeta: simplevent.EventMeta{Type: bridgev2.RemoteEventChatResync, CreatePortal: true,
			PortalKey: networkid.PortalKey{ID: networkid.PortalID(chat), Receiver: "me"}},
		CheckNeedsBackfillFunc: func(context.Context, *database.Message) (bool, error) { return true, nil },
	})
}

// Some networks don't send what was written while the computer was off. It has to be
// asked for, or nobody would ever know about it.
func TestMessagesFromWhileTheComputerWasOff(t *testing.T) {
	for _, name := range []string{"messenger", "instagram", "discord"} {
		t.Run(name, func(t *testing.T) {
			r := newRigOn(t, name)
			r.connect()
			r.remote("anna", "m1", bridgev2.RemoteEventMessage, "", text("before"))
			if p := r.signal.next(t, "send").Params; p["message"] != "before" {
				t.Fatalf("send: %v", p)
			}
			now := time.Now().Add(time.Second)
			r.net.missed = map[networkid.PortalID][]oldMessage{"anna": {{"m1", now.Add(-time.Minute), "before"}, {"m2", now, "are you there?"}, {"m3", now, "call me"}}}
			r.resync("anna")
			for _, want := range []string{"are you there?", "call me"} {
				if p := r.signal.next(t, "send").Params; p["message"] != want || p["groupId"] != "group-1" {
					t.Fatalf("send: %v, want %q", p, want)
				}
			}
			r.resync("anna") // nothing comes twice
			r.quietAfterReactions()
		})
	}
}

// One message that Signal refuses must not end the catching up, as the next new message
// would leave a gap that nobody ever hears about.
func TestCatchingUpGoesOnAfterARefusedMessage(t *testing.T) {
	r := newRigOn(t, "messenger")
	r.connect()
	r.firstMessage()
	now := time.Now().Add(time.Second)
	r.net.missed = map[networkid.PortalID][]oldMessage{"anna": {{"m2", now, "one"}, {"m3", now, "refused"}, {"m4", now, "two"}}}
	r.signal.set(func(f *fakeSignal) {
		f.hook = func(_ string, params map[string]any) error {
			if params["message"] == "refused" {
				return &signalcli.RPCError{Code: -1, Message: "no"}
			}
			return nil
		}
	})
	r.resync("anna")
	r.sent("one")
	r.sent("two")
	if got := r.notice(); !strings.Contains(got, "• Anna · FB: 1") {
		t.Fatalf("notice: %s", got)
	}
}

// After five minutes the engine lets newer messages overtake the catching up. If it gets
// cut off then, the rest never comes again, as the engine goes on from the newest one.
func TestCatchingUpIsOvertakenAndCutOff(t *testing.T) {
	if raceDetector() {
		t.Skip("it objects to how the engine leaves something to the background")
	}
	ticks := bridgev2.EventHandlingTimeoutTicks
	bridgev2.EventHandlingTimeoutTicks = 0 // instead of waiting for five minutes
	t.Cleanup(func() { bridgev2.EventHandlingTimeoutTicks = ticks })
	r := newRigOn(t, "messenger")
	r.connect()
	r.firstMessage()
	now := time.Now().Add(time.Second)
	old := []oldMessage{{"m2", now, "one"}, {"m3", now, "two"}, {"m4", now, "three"}}
	r.net.missed = map[networkid.PortalID][]oldMessage{"anna": old}
	var allowed atomic.Value
	allowed.Store("")
	tried := make(chan string, 64)
	r.signal.set(func(f *fakeSignal) {
		f.hook = func(method string, params map[string]any) error {
			message, _ := params["message"].(string)
			if method != "send" || strings.Contains(allowed.Load().(string), message) {
				return nil
			}
			tried <- message
			return &signalcli.RPCError{Code: signalcli.CodeIO, Message: "no route to host"}
		}
	})
	r.resync("anna")
	if got := <-tried; got != "one" {
		t.Fatalf("tried %q first", got)
	}
	r.remoteAt(now.Add(time.Second), "anna", "m5", bridgev2.RemoteEventMessage, "", text("live"))
	for r.app.Hub.Waiting() < 2 {
		time.Sleep(time.Millisecond)
	}
	allowed.Store("one live")
	r.sent("live")
	for got := range tried {
		if got == "two" {
			break
		}
	}
	r.wouldMiss(1) // if the power went out right now
	r.net.missed["anna"] = append(old, oldMessage{"m5", now.Add(time.Second), "live"})
	r.restart()
	r.resync("anna")
	r.reachable()
	if got := r.notice(); !strings.Contains(got, "• Anna · FB: 2") {
		t.Fatalf("notice: %s", got)
	}
	r.quietAfterReactions()
}

// An album is one message. Once the engine has its first photo, it won't ask for the rest.
func TestAlbumIsCutOffInTheMiddle(t *testing.T) {
	r := newRigOn(t, "messenger")
	r.connect()
	r.firstMessage()
	r.signal.set(func(f *fakeSignal) {
		f.hook = func(method string, params map[string]any) error {
			if method == "send" && params["message"] != "first" {
				return &signalcli.RPCError{Code: signalcli.CodeIO, Message: "no route to host"}
			}
			return nil
		}
	})
	var parts []*bridgev2.ConvertedMessagePart
	for _, name := range []string{"first", "second", "third"} {
		parts = append(parts, &bridgev2.ConvertedMessagePart{ID: networkid.PartID(name), Type: event.EventMessage, Content: text(name)(nil)})
	}
	r.queue(&simplevent.Message[any]{
		EventMeta: simplevent.EventMeta{Type: bridgev2.RemoteEventMessage, PortalKey: networkid.PortalKey{ID: "anna", Receiver: "me"},
			Sender: bridgev2.EventSender{Sender: "anna"}, Timestamp: time.Now()},
		ID: "album",
		ConvertMessageFunc: func(context.Context, *bridgev2.Portal, bridgev2.MatrixAPI, any) (*bridgev2.ConvertedMessage, error) {
			return &bridgev2.ConvertedMessage{Parts: parts}, nil
		},
	})
	r.sent("first")
	r.wouldMiss(1) // if the power went out right now
	r.restart()
	r.reachable()
	if got := r.notice(); !strings.Contains(got, "• Anna · FB: 2") {
		t.Fatalf("notice: %s", got)
	}
}

// quietAfterReactions is quiet, but lets the reactions of caught-up messages pass.
func (r *rig) quietAfterReactions() {
	r.Helper()
	for {
		select {
		case call := <-r.signal.calls:
			if call.Method != "sendReaction" {
				r.Fatalf("Signal unexpectedly asked to %s %v", call.Method, call.Params)
			}
		case <-time.After(300 * time.Millisecond):
			return
		}
	}
}

// The first connection must not bring years of old messages with it.
func TestOldMessagesStayOut(t *testing.T) {
	r := newRigOn(t, "messenger")
	r.connect()
	r.net.missed = map[networkid.PortalID][]oldMessage{
		"anna":   {{"o1", time.Now().Add(-48 * time.Hour), "last week's news"}, {"o2", time.Now().Add(-time.Hour), "an hour before"}},
		"family": {{"f1", time.Now().Add(-24 * time.Hour), "old"}, {"f2", time.Now().Add(time.Second), "new"}},
	}
	r.resync("anna")
	r.quiet() // not even a group
	// In a chat that was never shown, only what is new arrives.
	r.resync("family")
	if p := r.signal.next(t, "send").Params; p["message"] != "Anna\nnew" {
		t.Fatalf("send: %v", p)
	}
}

// Signal shows when the bot passed a message on. That is no use for one that waited
// all night.
func TestLateMessagesSayWhenTheyWereWritten(t *testing.T) {
	r := newRig(t)
	r.connect()
	ctx := context.Background()
	if err := r.app.Hub.Store.Set(ctx, "since:whatsapp", "0"); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-8 * 24 * time.Hour)
	r.remoteAt(at, "anna", "m1", bridgev2.RemoteEventMessage, "", text("call me in ten minutes"))
	when := at.Format("Mon 2 Jan 15:04")
	p := r.signal.next(t, "send").Params
	if p["message"] != "Sent "+when+"\ncall me in ten minutes" || p["textStyles"].([]any)[0] != "0:21:ITALIC" && p["textStyles"].([]any)[0] != "0:20:ITALIC" {
		t.Fatalf("send: %v", p)
	}
	r.remoteAt(at, "family", "g1", bridgev2.RemoteEventMessage, "", text("dinner?"))
	if p = r.signal.next(t, "send").Params; p["message"] != "Anna · "+when+"\ndinner?" || p["textStyles"].([]any)[0] != "0:4:BOLD" {
		t.Fatalf("send: %v", p)
	}
	r.remoteAt(time.Now().Add(-time.Minute), "anna", "m2", bridgev2.RemoteEventMessage, "", text("just now"))
	if p = r.signal.next(t, "send").Params; p["message"] != "just now" {
		t.Fatalf("send: %v", p)
	}
}

// signal-cli hands over the whole text, and the same text again as a file.
func TestLongTextIsOneMessage(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	long := strings.Repeat("zażółć gęślą jaźń ", 200)
	r.file("long.txt", long)
	att := signalcli.Attachment{ID: "long.txt", ContentType: "text/x-signal-plain", Size: int64(len(long))}
	r.from("owner", "group-1", signalcli.DataMessage{Message: long, Attachments: []signalcli.Attachment{att}})
	r.expect("m.text:" + long)
	if _, err := os.Stat(filepath.Join(r.app.Config.DataDir, "signal", "attachments", "long.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file stays behind: %v", err)
	}
	// If its second half couldn't be fetched, half a message must not go out.
	r.from("owner", "group-1", signalcli.DataMessage{Message: long[:1000], Attachments: []signalcli.Attachment{att}})
	r.expectWarning("Not delivered")
	r.quiet()
}

// signal-cli also announces a file that it failed to download.
func TestFileThatNeverArrived(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.from("owner", "group-1", signalcli.DataMessage{Message: "look", Attachments: []signalcli.Attachment{{ID: "gone.jpg", ContentType: "image/jpeg"}}})
	r.expectWarning("Not delivered: Signal didn't hand over the file")
	r.quiet()
}

// Networks that give up have to be started again, as the panel and the warning say
// that the bridge keeps trying.
func TestNetworksKeepTrying(t *testing.T) {
	r := newRig(t)
	cfg := r.app.network("whatsapp").bridge.Config
	if cfg.UnknownErrorAutoReconnect < time.Minute || cfg.UnknownErrorMaxAutoReconnects < 100000 {
		t.Errorf("tries again after %s, %d times", cfg.UnknownErrorAutoReconnect, cfg.UnknownErrorMaxAutoReconnects)
	}
}

package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"

	"only-signal/internal/front"
	"only-signal/internal/signalcli"
)

func init() { stopPatience = 300 * time.Millisecond }

// notice waits for something the bot says in the direct chat.
func (r *rig) notice() string {
	r.Helper()
	for {
		p := r.signal.next(r.T, "send").Params
		if msg, _ := p["message"].(string); p["groupId"] == nil {
			return msg
		}
	}
}

// Shutting the computer down right after writing must not lose the message without a word.
func TestStoppingWhileTheOwnerWrites(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.net.slow = make(chan struct{})
	r.from("owner", "group-1", signalcli.DataMessage{Message: "slow one"})
	r.from("owner", "group-1", signalcli.DataMessage{Message: "right behind it"})
	r.restart()
	if got := r.notice(); !strings.Contains(got, "stopped") || strings.Count(got, "• Anna · WA: ") != 2 {
		t.Fatalf("notice: %s", got)
	}
	r.quiet()
	r.restart() // said once
	r.signal.next(t, "listAccounts")
	r.quiet()
}

// What is nearly done gets the time to finish.
func TestStoppingWaitsAMoment(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.net.slow = make(chan struct{}, 1)
	r.from("owner", "group-1", signalcli.DataMessage{Message: "slow one"})
	r.from("owner", "group-1", signalcli.DataMessage{Message: "right behind it"})
	r.net.slow <- struct{}{}
	r.restart()
	r.expect("m.text:slow one")
	r.expect("m.text:right behind it")
	r.signal.next(t, "listAccounts")
	r.quiet()
}

// WhatsApp and Telegram count a message as delivered once the engine has it, and never send
// it again.
func TestStoppingWhileSignalIsUnreachable(t *testing.T) {
	for name, label := range map[string]string{"whatsapp": "WA", "telegram": "TG"} {
		t.Run(name, func(t *testing.T) {
			r := newRigOn(t, name)
			r.connect()
			r.firstMessage()
			r.remote("family", "f1", bridgev2.RemoteEventMessage, "", text("hi all"))
			r.signal.next(t, "send")
			r.signal.set(func(f *fakeSignal) {
				f.hook = func(string, map[string]any) error {
					return &signalcli.RPCError{Code: signalcli.CodeIO, Message: "no route to host"}
				}
			})
			for _, id := range []networkid.MessageID{"m2", "m3", "m4"} {
				r.remote("anna", id, bridgev2.RemoteEventMessage, "", text("are you there?"))
			}
			r.remote("family", "f2", bridgev2.RemoteEventMessage, "", text("dinner?"))
			r.app.stopNetworks()
			r.signal.set(func(f *fakeSignal) { f.hook = nil })
			r.restart()
			if got := r.notice(); !strings.Contains(got, "• Anna · "+label+": 3\n• Family · "+label+": 1") {
				t.Fatalf("notice: %s", got)
			}
		})
	}
}

// Messenger is asked again for what it sent last, so telling the owner to go and look for
// it would only confuse.
func TestStoppingWhatComesAgainAnyway(t *testing.T) {
	r := newRigOn(t, "messenger")
	r.connect()
	r.firstMessage()
	r.signal.set(func(f *fakeSignal) {
		f.hook = func(string, map[string]any) error {
			return &signalcli.RPCError{Code: signalcli.CodeIO, Message: "no route to host"}
		}
	})
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("are you there?"))
	r.app.stopNetworks()
	r.signal.set(func(f *fakeSignal) { f.hook = nil })
	r.restart()
	r.signal.next(t, "listAccounts")
	r.quiet()
	now := time.Now().Add(time.Second)
	r.net.missed = map[networkid.PortalID][]oldMessage{"anna": {{"m2", now, "are you there?"}}}
	r.resync("anna")
	if p := r.signal.next(t, "send").Params; p["message"] != "are you there?" || p["groupId"] != "group-1" {
		t.Fatalf("send: %v", p)
	}
}

// afterPowerCut opens what the next start would find if the power went out now.
func (r *rig) afterPowerCut() *front.Store {
	r.Helper()
	disk := r.TempDir()
	for _, name := range []string{"only-signal.db", "only-signal.db-wal"} {
		data, err := os.ReadFile(filepath.Join(r.app.Config.DataDir, name))
		if err == nil {
			err = os.WriteFile(filepath.Join(disk, name), data, 0o600)
		}
		if err != nil {
			r.Fatal(err)
		}
	}
	store, err := front.OpenStore(filepath.Join(disk, "only-signal.db"))
	if err != nil {
		r.Fatal(err)
	}
	return store
}

// wouldMiss waits until the next start would report this many messages as missed.
func (r *rig) wouldMiss(want int) {
	r.Helper()
	for deadline := time.Now().Add(6 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		store := r.afterPowerCut()
		counts, err := store.Missed(context.Background())
		store.Close()
		total := 0
		for _, count := range counts {
			total += count
		}
		if err == nil && total == want {
			return
		} else if err != nil || time.Now().After(deadline) {
			r.Fatalf("%d messages would be reported, want %d, %v", total, want, err)
		}
	}
}

// A power cut leaves no time to note anything. So a message that has to wait for Signal is
// noted before, and the note goes away once it arrived.
func TestPowerCutWhileAMessageWaits(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.wouldMiss(0)
	r.unreachable()
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("are you there?"))
	r.wouldMiss(1)
	r.reachable()
	r.sent("are you there?")
	r.wouldMiss(0)
}

// The report has to wait for Signal too, and must not get lost meanwhile.
func TestPowerCutWhileTheReportWaits(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.setErrs(&signalcli.RPCError{Code: -1, Message: "no"})
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("one"))
	r.wouldMiss(1)
	tried := r.unreachable()
	r.restart()
	<-tried
	r.wouldMiss(1)
	r.reachable()
	if got := r.notice(); !strings.Contains(got, "• Anna · WA: 1") {
		t.Fatalf("notice: %s", got)
	}
	r.wouldMiss(0) // said once
}

// While a report waits, more can go missing. Each message must be counted once.
func TestMoreGoesMissingWhileTheReportWaits(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	refused := &signalcli.RPCError{Code: -1, Message: "no"}
	r.setErrs(refused)
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("one"))
	r.wouldMiss(1)
	tried := make(chan struct{}, 64)
	r.signal.set(func(f *fakeSignal) {
		f.hook = func(method string, params map[string]any) error {
			if method != "send" {
				return nil
			} else if params["message"] == "two" {
				return refused
			}
			tried <- struct{}{}
			return &signalcli.RPCError{Code: signalcli.CodeIO, Message: "no route to host"}
		}
	})
	r.restart()
	<-tried
	r.remote("anna", "m3", bridgev2.RemoteEventMessage, "", text("two"))
	r.wouldMiss(2)
	r.reachable()
	told := 0
	for told < 2 {
		msg, label := r.notice(), "• Anna · WA: "
		count, err := strconv.Atoi(msg[strings.Index(msg, label)+len(label):])
		if err != nil {
			t.Fatal(err)
		}
		told += count
	}
	if told != 2 {
		t.Fatalf("told about %d messages, want 2", told)
	}
	r.wouldMiss(0)
}

// A call link is on its way from the owner like anything else they send.
func TestPowerCutWhileACallLinkIsOnItsWay(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.net.slow = make(chan struct{})
	noted := func(want int) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			store := r.afterPowerCut()
			cutOff, err := store.CutOff(context.Background())
			store.Close()
			if err == nil && len(cutOff) == want {
				return
			} else if err != nil || time.Now().After(deadline) {
				t.Fatalf("noted: %v, %v, want %d", cutOff, err, want)
			}
		}
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "slow one"})
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/call"})
	noted(2)
	r.net.slow <- struct{}{}
	r.expect("m.text:slow one")
	if got := <-r.net.seen; !strings.Contains(got, "https://") {
		t.Fatalf("network got %q", got)
	}
	noted(0)
}

// A message can't be shown without its file, so it counts as missed.
func TestMessageWithALostFileIsReported(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", func(intent bridgev2.MatrixAPI) *event.MessageEventContent {
		uri, _, err := intent.UploadMedia(context.Background(), "!chat", []byte("x"), "x.jpg", "image/jpeg")
		if err != nil {
			t.Error(err)
		}
		r.app.Hub.Media.Discard(uri)
		return &event.MessageEventContent{MsgType: event.MsgImage, Body: "x.jpg", URL: uri}
	})
	r.remote("anna", "m3", bridgev2.RemoteEventMessage, "", text("did you see it?"))
	r.sent("did you see it?")
	r.expectWarning("Look in the original app for:\n• Anna · WA: 1")
}

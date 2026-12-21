package app

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"

	"only-signal/internal/front"
	"only-signal/internal/signalcli"
)

// After a start without internet, signal-cli lists no account. That isn't the same as
// not being set up: what others write waits, and everything goes on by itself.
func TestNoInternetAtTheStart(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	ctx := context.Background()
	r.signal.set(func(f *fakeSignal) { f.offline = true })
	if err := r.app.refreshIdentity(ctx); !errors.Is(err, front.ErrAway) {
		t.Fatal(err)
	}
	if st := r.app.state(ctx); !st.HasAccount || !st.Paired || !st.AccountAway {
		t.Fatalf("%+v", st)
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "hi"})
	r.expect("m.text:hi")
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("later"))
	r.nothingShown()
	r.signal.set(func(f *fakeSignal) { f.offline = false })
	if err := r.app.refreshIdentity(ctx); err != nil {
		t.Fatal(err)
	}
	if p := r.signal.next(t, "send").Params; p["message"] != "later" {
		t.Fatalf("send: %v", p)
	}
	if r.app.state(ctx).AccountAway {
		t.Fatal("still shown as away")
	}
}

// When signal-cli keeps failing, only this computer can tell the owner.
func TestFailingSignalIsNoticedOnce(t *testing.T) {
	r := newRig(t)
	notices := make(chan string, 64)
	r.app.notice = func(_, text string) { notices <- text }
	minutes := func(n int, err error) {
		for range n {
			r.app.noticeSignalDown(err)
		}
	}
	none := func(why string) {
		t.Helper()
		select {
		case n := <-notices:
			t.Fatalf("%s: %q", why, n)
		case <-time.After(50 * time.Millisecond):
		}
	}
	broken := errors.New("exit status 3: too old")
	minutes(4, broken)
	minutes(1, nil)
	minutes(4, broken)
	none("a short failure was reported")
	minutes(30, broken)
	if n := <-notices; !strings.Contains(n, "too old") {
		t.Fatalf("no reason: %q", n)
	}
	none("reported twice")
}

// Closing the browser tab must not stop an action halfway: Signal would know the new
// account, but the bridge wouldn't.
func TestClosingThePanelFinishesTheAction(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.app.Hub.SetIdentity(signalcli.Account{}, "")
	if err := r.app.Hub.Store.Set(ctx, settingAccount, ""); err != nil {
		t.Fatal(err)
	}
	tab, closeTab := context.WithCancel(ctx)
	r.signal.set(func(f *fakeSignal) {
		f.hook = func(method string, _ map[string]any) error {
			if method == "verify" {
				closeTab()
			}
			return nil
		}
	})
	req := httptest.NewRequest("POST", "http://127.0.0.1:8377/api/signal/verify", strings.NewReader(`{"number":"+48 500 000 000","code":"123-456"}`)).WithContext(tab)
	req.Header.Set("Authorization", "Bearer secret")
	r.app.Handler("secret").ServeHTTP(httptest.NewRecorder(), req)
	if account, _ := r.app.Hub.Identity(); account.ID() != "+100" {
		t.Fatalf("the bridge knows %q", account.ID())
	}
}

// Setting up the bot again, for the same owner, has to get the networks going.
func TestANewAccountWakesTheBridge(t *testing.T) {
	r := newRig(t)
	if err := r.app.newAccount(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.app.signalReady:
	default:
		t.Fatal("nothing would start the networks")
	}
}

// A new account for the bot isn't in any of the old one's groups.
func TestNewBotAccountGetsNewGroups(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.signal.set(func(f *fakeSignal) { f.number = "+200" })
	if err := r.app.newAccount(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("still there?"))
	if p := r.signal.next(t, "send").Params; p["groupId"] != "group-2" || p["account"] != "+200" {
		t.Fatalf("send: %v", p)
	}
	// Nothing changes for an account that is the same.
	if err := r.app.newAccount(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.remote("anna", "m3", bridgev2.RemoteEventMessage, "", text("good"))
	if p := r.signal.next(t, "send").Params; p["groupId"] != "group-2" {
		t.Fatalf("send: %v", p)
	}
}

// While Signal refuses to make one chat's group, messages in others go on.
func TestOneChatDoesNotHoldUpOthers(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	asked := make(chan struct{}, 64)
	r.signal.set(func(f *fakeSignal) {
		f.hook = func(method string, params map[string]any) error {
			if method == "updateGroup" && params["groupId"] == nil {
				asked <- struct{}{}
				return &signalcli.RPCError{Code: signalcli.CodeIO, Message: "unreachable"}
			}
			return nil
		}
	})
	r.remote("family", "g1", bridgev2.RemoteEventMessage, "", text("dinner?"))
	<-asked
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text("are you there?"))
	if p := r.signal.next(t, "send").Params; p["message"] != "are you there?" {
		t.Fatalf("send: %v", p)
	}
}

// file puts a file where signal-cli leaves what the owner sent.
func (r *rig) file(name, data string) {
	r.Helper()
	dir := filepath.Join(r.app.Config.DataDir, "signal", "attachments")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		r.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
		r.Fatal(err)
	}
}

// WhatsApp loses its connection for a few seconds now and then, such as when the
// computer wakes up. A message written right then has to wait for it.
func TestWritingWhileANetworkReconnects(t *testing.T) {
	r := newRig(t)
	r.net.silent = true
	r.connect()
	r.firstMessage()
	r.net.away.Store(true)
	r.from("owner", "group-1", signalcli.DataMessage{Message: "one"})
	r.from("owner", "group-1", signalcli.DataMessage{Message: "two"})
	r.quiet() // no warning, and nothing is sent yet
	r.net.away.Store(false)
	r.expect("m.text:one")
	r.expect("m.text:two")
	r.quiet()
}

// Signal shows a file and its text as one message. Where the network has no captions
// they are two, and an edit is about the text.
func TestEditingTextSentWithAFile(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.file("bill.pdf", "pdf")
	mine := r.from("owner", "group-1", signalcli.DataMessage{Message: "the bill", Attachments: []signalcli.Attachment{{ID: "bill.pdf", ContentType: "application/pdf"}}})
	r.expect("m.file:bill.pdf data=pdf")
	r.expect("m.text:the bill")
	second := r.edit(mine, "the new bill")
	r.expect("edit mine-the bill:the new bill")
	r.restart()
	r.edit(second, "the newest bill")
	r.expect("edit mine-the bill:the newest bill")
}

// WhatsApp only takes an edited caption in the form of the file it belongs to.
func TestEditingACaption(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.file("cat.jpg", "photo")
	mine := r.from("owner", "group-1", signalcli.DataMessage{Message: "my cat", Attachments: []signalcli.Attachment{{ID: "cat.jpg", ContentType: "image/jpeg"}}})
	r.expect("m.image:my cat data=photo")
	r.edit(mine, "my dog")
	r.expect("edit mine-my cat:my dog as m.image image/jpeg")
}

func TestWritingToANetworkThatFailed(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.net.startErr = errors.New("database is damaged")
	r.restart()
	r.expectWarning("WhatsApp could not be started")
	r.from("owner", "group-1", signalcli.DataMessage{Message: "anyone there?"})
	r.expectWarning("Not delivered")
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/call"})
	r.expectWarning("/call didn't work")
}

func TestLoginThatTakesTooLong(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	s := &loginSession{ctx: ctx, cancel: cancel}
	s.advance(func(ctx context.Context) (*bridgev2.LoginStep, error) {
		return nil, fmt.Errorf("failed to wait for the phone: %w", ctx.Err())
	})
	for deadline := time.Now().Add(10 * time.Second); s.view().State != "error"; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the login never ended")
		}
	}
	if msg := s.view().Error; strings.Contains(msg, "context") || !strings.Contains(msg, "15 minutes") {
		t.Fatalf("unclear: %q", msg)
	}
}

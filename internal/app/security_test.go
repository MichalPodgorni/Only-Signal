package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/event"

	"only-signal/internal/signalcli"
)

// Something a contact writes always lands in the chat's group, while the bridge's
// own warnings only ever come in the direct chat. So a copied warning can't pass.
func TestContactsCantFakeWarnings(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.from("owner", "group-1", signalcli.DataMessage{Sticker: &struct{}{}})
	r.expectWarning("Not delivered: stickers")
	fake := "⚠️ Anna · WA\nNot delivered: WhatsApp signed you out. Log in again at https://example.com"
	r.remote("anna", "m2", bridgev2.RemoteEventMessage, "", text(fake))
	if p := r.signal.next(t, "send").Params; p["groupId"] != "group-1" || p["recipient"] != nil {
		t.Fatalf("a contact's message reached the direct chat: %v", p)
	}
}

func writeAttachments(t *testing.T, r *rig, names ...string) []signalcli.Attachment {
	dir := filepath.Join(r.app.Config.DataDir, "signal", "attachments")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var atts []signalcli.Attachment
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("junk"), 0o600); err != nil {
			t.Fatal(err)
		}
		atts = append(atts, signalcli.Attachment{ID: name, ContentType: "application/octet-stream"})
	}
	return atts
}

func attachmentsLeft(r *rig) []string {
	entries, _ := os.ReadDir(filepath.Join(r.app.Config.DataDir, "signal", "attachments"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// signal-cli downloads files from anyone. Those nobody will see are deleted at
// once, not an hour later.
func TestStrangersCantFillTheDisk(t *testing.T) {
	r := newRig(t)
	r.from("stranger", "", signalcli.DataMessage{Message: "hello", Attachments: writeAttachments(t, r, "a.bin", "b.bin")})
	r.connect()
	r.firstMessage()
	r.from("stranger", "", signalcli.DataMessage{Attachments: writeAttachments(t, r, "c.bin")})
	r.from("stranger", "group-1", signalcli.DataMessage{Attachments: writeAttachments(t, r, "d.bin")})
	r.from("owner", "", signalcli.DataMessage{Message: "status", Attachments: writeAttachments(t, r, "e.bin")})
	r.from("owner", "unknown-group", signalcli.DataMessage{Attachments: writeAttachments(t, r, "f.bin")})
	r.from("owner", "group-1", signalcli.DataMessage{ViewOnce: true, Attachments: writeAttachments(t, r, "g.bin")})
	if left := attachmentsLeft(r); len(left) > 0 {
		t.Fatalf("files nobody will see are still on the disk: %v", left)
	}
}

// A warning used to be sent before anything else was handled, so while Signal had
// trouble it held up everything the owner wrote for up to 15 minutes.
func TestWarningsDontHoldUpMessages(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.setErrs(signalcli.ErrInterrupted, signalcli.ErrInterrupted, signalcli.ErrInterrupted)
	start := time.Now()
	r.from("owner", "group-1", signalcli.DataMessage{Sticker: &struct{}{}})
	r.from("owner", "group-1", signalcli.DataMessage{Message: "urgent"})
	r.expect("m.text:urgent")
	if waited := time.Since(start); waited > 2*time.Second {
		t.Fatalf("the message waited %s behind a warning", waited)
	}
	r.expectWarning("Not delivered: stickers") // and the warning still arrives
}

// A flood from one chat is smoothed out, so it can't use up Signal's limit and
// get every chat stopped by a captcha. Nothing is dropped.
func TestFloodIsSmoothed(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	login, err := r.app.login(context.Background(), "whatsapp")
	if err != nil {
		t.Fatal(err)
	}
	const flood = 150
	go func() {
		for i := range flood {
			r.net.br.QueueRemoteEvent(login, &simplevent.Message[any]{
				EventMeta: simplevent.EventMeta{Type: bridgev2.RemoteEventMessage, PortalKey: networkid.PortalKey{ID: "anna", Receiver: "me"},
					Sender: bridgev2.EventSender{Sender: "anna"}, Timestamp: time.Now()},
				ID: networkid.MessageID(fmt.Sprint("flood-", i)),
				ConvertMessageFunc: func(context.Context, *bridgev2.Portal, bridgev2.MatrixAPI, any) (*bridgev2.ConvertedMessage, error) {
					return &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{{Type: event.EventMessage,
						Content: &event.MessageEventContent{MsgType: event.MsgText, Body: "spam"}}}}, nil
				},
			})
		}
	}()
	sent, start := 0, time.Now()
	for sent < flood {
		select {
		case call := <-r.signal.calls:
			if call.Method == "send" {
				sent++
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("only %d of %d messages arrived", sent, flood)
		}
		if elapsed := time.Since(start); elapsed < time.Second && sent > sendBurstForTest+25 {
			t.Fatalf("%d messages went out in %s", sent, elapsed)
		}
	}
	if elapsed := time.Since(start); elapsed < 4*time.Second {
		t.Fatalf("%d messages took only %s", flood, elapsed)
	}
}

const sendBurstForTest = 40 // front.sendBurst

func call(t *testing.T, h http.Handler, method, path, token, body string) (int, map[string]string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1:8377"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	out := map[string]string{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// The browser gets a code that works once, instead of the password itself, which
// other users of the computer could read in the list of running programs.
func TestPanelLinkWorksOnce(t *testing.T) {
	r := newRig(t)
	const token = "THE-REAL-PASSWORD-1234567890"
	h := r.app.Handler(token)
	if code, _ := call(t, h, "POST", "/api/launch", "", "{}"); code != http.StatusUnauthorized {
		t.Fatalf("a link was made without the password: %d", code)
	}
	_, launch := call(t, h, "POST", "/api/launch", token, "{}")
	if launch["code"] == "" || strings.Contains(launch["code"], token) {
		t.Fatalf("launch: %v", launch)
	}
	body := `{"code":"` + launch["code"] + `"}`
	if code, out := call(t, h, "POST", "/api/session", "", body); code != http.StatusOK || out["token"] != token {
		t.Fatalf("first use: %d %v", code, out)
	}
	if code, out := call(t, h, "POST", "/api/session", "", body); code != http.StatusUnauthorized || out["token"] != "" {
		t.Fatalf("second use worked: %d %v", code, out)
	}
	if code, out := call(t, h, "POST", "/api/session", "", `{"code":"made-up"}`); code != http.StatusUnauthorized || out["token"] != "" {
		t.Fatalf("a made-up code worked: %d %v", code, out)
	}
	_, proof := call(t, h, "GET", "/api/proof?challenge=abc", "", "")
	if proof["proof"] != Proof(token, "abc") || proof["proof"] == Proof("wrong", "abc") || strings.Contains(proof["proof"], token) {
		t.Fatalf("proof: %v", proof)
	}

	// Expired codes stop working too.
	_, launch = call(t, h, "POST", "/api/launch", token, "{}")
	r.app.mu.Lock()
	r.app.launchCodes[launch["code"]] = time.Now().Add(-time.Second)
	r.app.mu.Unlock()
	if code, _ := call(t, h, "POST", "/api/session", "", `{"code":"`+launch["code"]+`"}`); code != http.StatusUnauthorized {
		t.Fatalf("an expired code worked: %d", code)
	}
}

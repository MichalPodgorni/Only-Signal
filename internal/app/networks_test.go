package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"

	"only-signal/internal/i18n"
	"only-signal/internal/signalcli"
)

const goodHash = "0123456789abcdef0123456789abcdef"

// panel asks the bridge what the page would ask, and returns the error it shows.
func (r *rig) panel(method, path string, in any, out any) string {
	r.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		r.Fatal(err)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(string(body)))
	req.Host = "127.0.0.1:8377"
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	r.app.Handler("secret").ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		var why struct{ Error string }
		if err = json.Unmarshal(w.Body.Bytes(), &why); err != nil || why.Error == "" {
			r.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return why.Error
	}
	if out != nil {
		if err = json.Unmarshal(w.Body.Bytes(), out); err != nil {
			r.Fatal(err)
		}
	}
	return ""
}

func (r *rig) state() (st State) {
	r.Helper()
	if problem := r.panel("GET", "/api/state", nil, &st); problem != "" {
		r.Fatal(problem)
	}
	return st
}

// settings gives the bridge a settings file, as if it had been started with it.
func (r *rig) settings(text string) (read func() string) {
	r.Helper()
	path := filepath.Join(r.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		r.Fatal(err)
	}
	r.app.Config.File = path
	return func() string {
		raw, err := os.ReadFile(path)
		if err != nil {
			r.Fatal(err)
		}
		return string(raw)
	}
}

func (r *rig) polish() {
	i18n.Set("pl")
	r.Cleanup(func() { i18n.Set("en") })
}

func names(st State) (on, off []string) {
	for _, n := range st.Networks {
		on = append(on, n.ID)
	}
	for _, n := range st.Off {
		off = append(off, n.ID)
	}
	return on, off
}

func TestTurningOnTelegramInThePanel(t *testing.T) {
	r := newRig(t)
	r.connect()
	const before = "networks:\n  - whatsapp\n  # - telegram   # needs a key\n\ntelegram_api_id: 0 # from the site\n"
	file := r.settings(before)
	var asked []string
	var refuse error
	r.app.checkTelegramKey = func(_ context.Context, id int, hash string) error {
		asked = append(asked, hash)
		if id != 1234567 {
			t.Errorf("asked about %d", id)
		}
		return refuse
	}
	turnOn := func(id, hash string) string {
		return r.panel("POST", "/api/networks/on", map[string]string{"network": "telegram", "api_id": id, "api_hash": hash}, nil)
	}
	for _, key := range [][2]string{{"", ""}, {"abc", goodHash}, {"-5", goodHash}, {"0", goodHash}, {"99999999999", goodHash}, {"1234567", ""}, {"1234567", goodHash[1:]}, {"1234567", strings.Repeat("x", 32)}} {
		if problem := turnOn(key[0], key[1]); !strings.Contains(problem, "api_") {
			t.Errorf("%q: %q", key, problem)
		}
	}
	if len(asked) != 0 {
		t.Errorf("asked Telegram about %q", asked)
	}
	// Telegram's no changes nothing.
	refuse = errors.New("no such key")
	if problem := turnOn("1234567", goodHash); problem != "no such key" || file() != before {
		t.Errorf("%q, and the file is\n%s", problem, file())
	}
	if on, off := names(r.state()); !slices.Equal(on, []string{"whatsapp"}) || !slices.Equal(off, []string{"messenger", "instagram", "telegram", "discord"}) {
		t.Errorf("on %v, off %v", on, off)
	}

	refuse = nil
	if problem := turnOn(" 1234567 ", " "+strings.ToUpper(goodHash)+"\n"); problem != "" {
		t.Fatal(problem)
	}
	want := "networks:\n  - whatsapp\n  - telegram   # needs a key\n\ntelegram_api_id: 1234567 # from the site\ntelegram_api_hash: \"" + goodHash + "\"\n"
	if file() != want {
		t.Errorf("the file is\n%s", file())
	}
	st := r.state()
	if on, off := names(st); !slices.Equal(on, []string{"whatsapp", "telegram"}) || slices.Contains(off, "telegram") {
		t.Fatalf("on %v, off %v", on, off)
	}
	// It runs already, so an account can be connected without a restart.
	if tg := st.Networks[1]; len(tg.Flows) != 2 || tg.Status.Failed || tg.Status.Text != "not connected" {
		t.Errorf("%+v", tg)
	}
	if _, ok := r.app.Hub.Since(context.Background(), "telegram"); !ok {
		t.Error("old messages could come in")
	}
	if problem := turnOn("1234567", goodHash); problem != "" || file() != want {
		t.Errorf("pressed twice: %q\n%s", problem, file())
	}
	// The network that ran before isn't disturbed.
	r.remote("anna", "m1", bridgev2.RemoteEventMessage, "", text("hello"))
	if p := r.signal.next(t, "send").Params; p["message"] != "hello" {
		t.Errorf("send: %v", p)
	}
}

func TestTurningOnANetworkBeforePairing(t *testing.T) {
	r := newRig(t)
	r.settings("networks: [whatsapp]")
	if problem := r.panel("POST", "/api/networks/on", map[string]string{"network": "icq"}, nil); !strings.Contains(problem, "icq") {
		t.Errorf("got %q", problem)
	}
	if problem := r.panel("POST", "/api/networks/on", map[string]string{"network": "discord"}, nil); problem != "" {
		t.Fatal(problem)
	}
	if n := r.app.network("discord"); n == nil || r.app.isStarted() {
		t.Fatal("not prepared, or started without an owner")
	}
	r.connect() // starts both
	if st := r.state(); len(st.Networks) != 2 || st.Networks[1].Status.Failed || len(st.Networks[1].Flows) == 0 {
		t.Errorf("%+v", st.Networks)
	}
}

func TestWithoutASettingsFileNothingIsTurnedOn(t *testing.T) {
	r := newRig(t)
	r.app.Config.File = filepath.Join(t.TempDir(), "gone.yaml")
	if problem := r.panel("POST", "/api/networks/on", map[string]string{"network": "discord"}, nil); !strings.Contains(problem, "gone.yaml") {
		t.Errorf("got %q", problem)
	}
	if on, _ := names(r.state()); len(on) != 1 || r.app.network("discord") != nil {
		t.Errorf("turned on %v", on)
	}
}

func TestChangingTheLanguage(t *testing.T) {
	r := newRig(t)
	r.connect()
	file := r.settings("networks: [whatsapp]\nlanguage: en # or pl\n")
	t.Cleanup(func() { i18n.Set("en") })
	page := func() string {
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = "127.0.0.1:8377"
		w := httptest.NewRecorder()
		r.app.Handler("secret").ServeHTTP(w, req)
		return w.Body.String()
	}
	if st := r.state(); st.Language != "en" || !strings.Contains(page(), `<html lang="en">`) {
		t.Errorf("starts in %q", st.Language)
	}
	if problem := r.panel("POST", "/api/language", map[string]string{"language": "de"}, nil); !strings.Contains(problem, `"de"`) {
		t.Errorf("got %q", problem)
	}
	if problem := r.panel("POST", "/api/language", map[string]string{"language": "pl"}, nil); problem != "" {
		t.Fatal(problem)
	}
	st := r.state()
	if st.Language != "pl" || st.Networks[0].Status.Text != "połączono" || !strings.Contains(page(), `<html lang="pl">`) || file() != "networks: [whatsapp]\nlanguage: pl # or pl\n" {
		t.Errorf("%q, %q\n%s", st.Language, st.Networks[0].Status.Text, file())
	}
	if problem := r.panel("POST", "/api/login/submit", map[string]string{"network": "discord"}, nil); problem != "zacznij logowanie od nowa" {
		t.Errorf("got %q", problem)
	}
}

func TestPolishCommands(t *testing.T) {
	r := newRig(t)
	r.connect()
	ctx := context.Background()
	if got := r.app.control(ctx, "czaty"); !strings.HasPrefix(got, "Send these to me") {
		t.Errorf("in English: %q", got)
	}
	r.polish()
	for in, want := range map[string]string{
		"status": "WhatsApp: połączono", "czat": "Która sieć? Na przykład: czat wa", "chat": "Która sieć? Na przykład: chat wa",
		"Zadzwoń wa": "Kto? Na przykład: zadzwoń wa ania", "zadzwon wa": "Kto? Na przykład: zadzwon wa ania",
		"pomoc": "szukaj ania", "cokolwiek": "szukaj ania", "czaty": "Nie ma jeszcze żadnych czatów", "chats": "Nie ma jeszcze żadnych czatów",
		"pokaż": "Żaden czat nie jest ukryty", "POKAZ": "Żaden czat nie jest ukryty", "szukaj anna": "• Anna Nowak (+48A)", "szukaj nikt": "Nie znaleziono nikogo: nikt.",
		"ustawienia dc": "Te możesz zmienić tylko Ty:\n", "prywatnie ig": "Wyślij ustawienia ig,",
	} {
		if got := r.app.control(ctx, in); !strings.Contains(got, want) {
			t.Errorf("%q answered %q, want %q", in, got, want)
		}
	}

	r.firstMessage()
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/kto"})
	if got := r.signal.next(t, "send").Params["message"]; got != "Osoby w tym czacie: 2\n• Anna\n• Ty" {
		t.Errorf("/kto answered %q", got)
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/nazwa Ania z pracy"})
	if got := r.signal.next(t, "updateGroup").Params["name"]; got != "Ania z pracy · WA" {
		t.Errorf("renamed to %q", got)
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/zadzwoń"})
	if got := r.signal.next(t, "send").Params["message"].(string); !strings.HasPrefix(got, "📞 Wysyłam ten link") {
		t.Errorf("/zadzwoń answered %q", got)
	}
	if got := <-r.net.seen; !strings.HasPrefix(got, "m.text:Porozmawiajmy.") {
		t.Errorf("they got %q", got)
	}
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/kto to jest?"}) // that is for them
	r.expect("m.text:/kto to jest?")
	r.from("owner", "group-1", signalcli.DataMessage{Message: "please fail"})
	r.expectWarning("Nie dostarczono: server said no\n> please fail")
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/ukryj"})
	if got := r.signal.next(t, "send").Params["message"].(string); !strings.Contains(got, "wyślij mi: pokaż Ania z pracy") {
		t.Errorf("/ukryj answered %q", got)
	}
	if got := r.app.control(ctx, "pokaz ania z pracy"); got != "Znów na Twojej liście w Signalu:\n• Ania z pracy · WA" {
		t.Errorf("brought back: %q", got)
	}
}

// While the bridge speaks English, a Polish word after / is a message like any other.
func TestPolishCommandsAreOnlyForPolish(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.firstMessage()
	r.from("owner", "group-1", signalcli.DataMessage{Message: "/kto"})
	r.expect("m.text:/kto")
}

func TestNoticesFromTheNetworksInPolish(t *testing.T) {
	r := newRig(t)
	r.connect()
	r.polish()
	say := func(id string, msg event.MessageEventContent) string {
		r.remote("anna", networkid.MessageID(id), bridgev2.RemoteEventMessage, "", func(bridgev2.MatrixAPI) *event.MessageEventContent { return &msg })
		return r.signal.next(t, "send").Params["message"].(string)
	}
	call := &event.BeeperActionMessage{Type: event.BeeperActionMessageCall}
	if got := say("1", event.MessageEventContent{MsgType: event.MsgText, Body: "Incoming call. Use the WhatsApp app to answer.", BeeperActionMessage: call}); !strings.HasPrefix(got, "📞 Połączenie przychodzące.") || !strings.Contains(got, "/zadzwoń") {
		t.Errorf("a call: %q", got)
	}
	if got := say("2", event.MessageEventContent{MsgType: event.MsgNotice, Body: "Pinned a message"}); got != "Przypięto wiadomość" {
		t.Errorf("a notice: %q", got)
	}
	// What a person writes stays as they wrote it.
	if got := say("3", event.MessageEventContent{MsgType: event.MsgText, Body: "Pinned a message"}); got != "Pinned a message" {
		t.Errorf("a message: %q", got)
	}
}

// Signal has no way to show these, and would offer a file that nothing opens.
func TestAnimatedStickers(t *testing.T) {
	r := newRig(t)
	r.connect()
	sticker := func(id, mime, body, fileName string) map[string]any {
		r.remote("anna", networkid.MessageID(id), bridgev2.RemoteEventMessage, "", func(intent bridgev2.MatrixAPI) *event.MessageEventContent {
			uri, _, err := intent.UploadMedia(context.Background(), "!x:signal", []byte("sticker"), "sticker", mime)
			if err != nil {
				t.Error(err)
			}
			return &event.MessageEventContent{URL: uri, Body: body, FileName: fileName, Info: &event.FileInfo{MimeType: mime}}
		})
		return r.signal.next(t, "send").Params
	}
	if p := sticker("1", "application/x-tgsticker", "😀", ""); p["message"] != "😀 (animated sticker)" || p["attachments"] != nil {
		t.Errorf("Telegram's: %v", p)
	}
	if p := sticker("2", "video/lottie+json", "sticker.json", "sticker.json"); p["message"] != "(animated sticker)" || p["attachments"] != nil {
		t.Errorf("one without a name: %v", p)
	}
	if p := sticker("3", "image/gif", "😀", ""); p["message"] != "" || len(p["attachments"].([]any)) != 1 {
		t.Errorf("one that Signal can show: %v", p)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if left, err := os.ReadDir(filepath.Join(r.app.Config.DataDir, "tmp")); err == nil && len(left) == 0 {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("left behind: %v %v", left, err)
		}
	}
}

func TestTellingYourself(t *testing.T) {
	r := newRig(t)
	if problem := r.panel("POST", "/api/tell", map[string]string{"text": "hello"}, nil); problem != "Signal is not set up yet" {
		t.Errorf("before pairing: %q", problem)
	}
	r.connect()
	if problem := r.panel("POST", "/api/tell", map[string]string{"text": "Backup done, 100% fine"}, nil); problem != "" {
		t.Fatal(problem)
	}
	if p := r.signal.next(t, "send").Params; p["message"] != "Backup done, 100% fine" || p["recipient"].([]any)[0] != "owner" || p["groupId"] != nil {
		t.Errorf("send: %v", p)
	}
}

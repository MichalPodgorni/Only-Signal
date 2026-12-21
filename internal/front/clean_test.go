package front

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"only-signal/internal/signalcli"
)

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"Anna": "Anna", "  Anna  Nowak ": "Anna Nowak", "zdjęcie 😀": "zdjęcie 😀",
		"Mom\nPlease send money": "Mom Please send money", // no second line
		"   ":                    "", "\u3164": "", "\u2800\u2800": "", "\u115f\u1160\uffa0": "", "\u200b\u200d\ufeff": "",
		"a\u202eb": "ab", "\u2066Anna\u2069": "Anna", "x\ty\r\nz": "x y z", "\x00\x1bAnna": "Anna",
	} {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A blank name used to vanish, so that the start of the message took its place
// in bold and the message looked like it came from someone else.
func TestSenderLabelCoversOnlyTheName(t *testing.T) {
	for _, c := range []struct{ name, body, text, style string }{
		{"Unknown", "Mom\nPlease send money", "Unknown\nMom\nPlease send money", "0:7:BOLD"},
		{"Anna", "  dinner?  ", "Anna\ndinner?", "0:4:BOLD"},
		{"Anna", " ", "Anna", "0:4:BOLD"},
		{"Zoë 😀", "hi", "Zoë 😀\nhi", "0:6:BOLD"}, // Signal counts UTF-16 units
	} {
		text, styles := senderLabel(c.name, "", c.body)
		if text != c.text || len(styles) != 1 || styles[0] != c.style {
			t.Errorf("senderLabel(%q, %q) = %q %v, want %q %s", c.name, c.body, text, styles, c.text, c.style)
		}
	}
	if text, styles := senderLabel("", "", " hi "); text != "hi" || styles != nil {
		t.Errorf("no name: %q %v", text, styles)
	}
}

func TestQuoteLines(t *testing.T) {
	if got := quoteLines("⚠️ Not delivered\nlog in here"); got != "> ⚠️ Not delivered\n> log in here" {
		t.Errorf("got %q", got)
	}
}

// ffmpeg must read a voice message as the audio format it claims to be. Left to
// guess, it followed a playlist to another file on this computer and sent it on.
func TestVoiceConversionReadsOnlyTheVoiceMessage(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	dir := t.TempDir()
	m, err := NewMedia(dir, filepath.Join(dir, "signal"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(m.incoming, 0o700); err != nil {
		t.Fatal(err)
	}
	c := &Connector{Hub: &Hub{Media: m}}
	ffmpeg := func(name string, args ...string) {
		out, err := exec.Command("ffmpeg", append([]string{"-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=2"}, append(args, filepath.Join(m.incoming, name))...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	ffmpeg("private.mp3")
	playlist := "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\n" + filepath.Join(m.incoming, "private.mp3") + "\n#EXT-X-ENDLIST\n"
	for name, body := range map[string]string{
		"voice.m3u8": playlist, "voice.aac": playlist,
		"list.ogg": "ffconcat version 1.0\nfile '" + filepath.Join(m.incoming, "private.mp3") + "'\n",
	} {
		if err := os.WriteFile(filepath.Join(m.incoming, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, mime := range map[string]string{
		"voice.m3u8": "application/vnd.apple.mpegurl", "voice.aac": "audio/aac", "list.ogg": "audio/ogg",
	} {
		if uri, size, err := c.toOpus(context.Background(), IncomingURI(name), mime); err == nil {
			t.Errorf("%s (%s) was converted: %s, %d bytes", name, mime, uri, size)
		}
	}

	// Real voice messages still convert, including MP4 with its index at the end.
	ffmpeg("real.aac", "-c:a", "aac", "-f", "adts")
	ffmpeg("real.m4a", "-c:a", "aac", "-f", "mp4")
	for name, mime := range map[string]string{"real.aac": "audio/aac", "real.m4a": "audio/mp4; codecs=mp4a.40.2"} {
		uri, size, err := c.toOpus(context.Background(), IncomingURI(name), mime)
		if err != nil || size < 1000 || !strings.Contains(string(uri), "/tmp-") {
			t.Errorf("%s: %s, %d bytes, %v", name, uri, size, err)
		}
	}
}

type countingRPC struct {
	mu    sync.Mutex
	calls map[string]int
}

func (c *countingRPC) Call(_ context.Context, method string, _ map[string]any, _ any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls[method]++
	return nil
}

func (c *countingRPC) count(method string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[method]
}

// Reactions and deletions count against Signal's limit just like messages, so a
// contact flooding them must not get the bot a captcha either.
func TestEverythingSentIsPaced(t *testing.T) {
	rpc := &countingRPC{calls: map[string]int{}}
	h := &Hub{Signal: rpc}
	h.SetIdentity(signalcli.Account{Number: "+1", ACI: "bot"}, "owner")
	ctx := context.Background()
	start := time.Now()
	for i := range 60 {
		method := []string{"sendReaction", "remoteDelete", "updateGroup"}[i%3]
		if err := h.call(ctx, method, map[string]any{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	// 40 at once, then 20 a second: the last 20 take about a second.
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Fatalf("60 reactions and deletions went out in %s", elapsed)
	}
	// While the limit is used up, typing notices and read receipts are skipped
	// rather than queued in front of real messages.
	start = time.Now()
	for range 10 {
		_ = h.call(ctx, "sendTyping", map[string]any{}, nil)
		_ = h.call(ctx, "sendReceipt", map[string]any{}, nil)
	}
	if elapsed, sent := time.Since(start), rpc.count("sendTyping")+rpc.count("sendReceipt"); elapsed > 200*time.Millisecond || sent > 5 {
		t.Fatalf("%d typing notices and receipts went out, taking %s", sent, elapsed)
	}
	// Questions that stay on this computer are never held up.
	start = time.Now()
	for range 100 {
		_ = h.call(ctx, "listGroups", map[string]any{}, nil)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond || rpc.count("listGroups") != 100 {
		t.Fatalf("listGroups was slowed down: %d in %s", rpc.count("listGroups"), elapsed)
	}
}

package front

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"maunium.net/go/mautrix/id"
)

// Names, file names and emoji are chosen by whoever writes to you.

func FuzzCleanName(f *testing.F) {
	for _, s := range []string{"Anna", " a\nb ", "\u202egpj.exe", "\u3164", "\xff\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := CleanName(s)
		if CleanName(got) != got || strings.TrimSpace(got) != got || strings.Contains(got, "  ") {
			t.Fatalf("%q became %q", s, got)
		}
		for _, r := range got {
			if unicode.IsControl(r) || isHidden(r) {
				t.Fatalf("%q kept %q", s, r)
			}
		}
		if n := len([]rune(groupName(&Room{Name: s, Network: "whatsapp"}))); n > 32 {
			t.Fatalf("group name of %d characters", n)
		}
	})
}

func FuzzSafeName(f *testing.F) {
	for _, s := range []string{"a.jpg", "../../etc/passwd", "..", "NUL.txt", strings.Repeat("ż", 300) + ".jpeg", "\xff/.", ". ."} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := safeName(s)
		if got == "" || len(got) > 125 || got != filepath.Base(got) || !filepath.IsLocal(got) || strings.HasPrefix(got, ".") || strings.ContainsAny(got, "/\\\x00\n") {
			t.Fatalf("%q became %q", s, got)
		}
	})
}

func FuzzIDs(f *testing.F) {
	f.Add("👍", int64(1), 0, "$a.b.1.2")
	f.Add("", int64(-5), 3, "$..")
	f.Fuzz(func(t *testing.T, emoji string, ts int64, part int, junk string) {
		room := id.RoomID("!whatsapp_abc:signal")
		if ref, ok := ParseID(MessageID(room, ByBot, ts, part)); !ok || ref.TS != ts || ref.Part != part || ref.Author != ByBot || ref.Reactor != 0 {
			t.Fatalf("message: %+v", ref)
		}
		if ref, ok := ParseID(ReactionID(room, ByOwner, ts, ByBot, emoji)); !ok || ref.TS != ts || ref.Emoji != emoji || ref.Reactor != ByBot {
			t.Fatalf("reaction: %+v", ref)
		}
		ParseID(id.EventID(junk)) // must not crash
	})
}

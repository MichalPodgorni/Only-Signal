package i18n

import (
	"maps"
	"strings"
	"testing"

	_ "go.mau.fi/mautrix-discord/pkg/connector"
	_ "go.mau.fi/mautrix-meta/pkg/connector"
	_ "go.mau.fi/mautrix-meta/pkg/igconnector"
	_ "go.mau.fi/mautrix-telegram/pkg/connector"
	_ "go.mau.fi/mautrix-whatsapp/pkg/connector"
	"go.mau.fi/util/l10n"
	"maunium.net/go/mautrix/bridgev2/status"
)

// These fail when an update of a network library adds or changes a text.

func TestEveryLoginTextHasPolish(t *testing.T) {
	gaps := func(text string) map[string]bool {
		found := map[string]bool{}
		for _, name := range placeholder.FindAllString(text, -1) {
			found[name] = true
		}
		return found
	}
	known := map[string]bool{}
	for _, entry := range l10n.CatalogAll() {
		if strings.HasPrefix(entry.Key, "provisioning-test:") {
			continue
		}
		known[entry.Key] = true
		if entry.PluralParam != "" {
			forms, ok := polishLoginPlural[entry.Key]
			if !ok {
				t.Errorf("no Polish for %s: %q", entry.Key, entry.English)
			}
			for _, text := range forms {
				if ok && !maps.Equal(gaps(entry.English), gaps(text)) {
					t.Errorf("%s: %q has other parts than %q", entry.Key, text, entry.English)
				}
			}
			continue
		}
		if text, ok := polishLogin[entry.Key]; !ok {
			t.Errorf("no Polish for %s: %q", entry.Key, entry.English)
		} else if !maps.Equal(gaps(entry.English), gaps(text)) {
			t.Errorf("%s: %q has other parts than %q", entry.Key, text, entry.English)
		}
	}
	if len(known) < 100 {
		t.Fatalf("only found %d texts", len(known))
	}
	for key := range polishLogin {
		if !known[key] {
			t.Errorf("not in use any more: %s", key)
		}
	}
	for key := range polishLoginPlural {
		if !known[key] {
			t.Errorf("not in use any more: %s", key)
		}
	}
}

func TestEveryConnectionStateHasPolish(t *testing.T) {
	if len(status.BridgeStateHumanErrors) < 50 {
		t.Fatalf("only found %d texts", len(status.BridgeStateHumanErrors))
	}
	for code, text := range status.BridgeStateHumanErrors {
		if _, ok := polishLibrary[text]; !ok {
			t.Errorf("no Polish for %s: %q", code, text)
		}
	}
}

func TestLibraryPatternsKeepTheirParts(t *testing.T) {
	for english, text := range polishLibrary {
		if n := strings.Count(text, gap); n != strings.Count(english, gap) && n != 0 {
			t.Errorf("%q has other parts than %q", text, english)
		}
	}
}

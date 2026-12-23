package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const testHash = "0123456789abcdef0123456789abcdef"

func turnOn(names ...string) func(*Config) {
	return func(c *Config) {
		for _, name := range names {
			if !slices.Contains(c.Networks, name) {
				c.Networks = append(c.Networks, name)
			}
		}
		if slices.Contains(names, "telegram") {
			c.TelegramAPIID, c.TelegramAPIHash = 1234567, testHash
		}
	}
}

func loadText(t *testing.T, text string) *Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, "")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestChangesKeepTheRestOfTheFile(t *testing.T) {
	cfg := loadText(t, Example)
	for _, edit := range []func(*Config){func(c *Config) { c.Language = "pl" }, func(c *Config) { c.KeepMessagesDays = 30 }, turnOn("discord"), turnOn("telegram")} {
		if err := cfg.Change(edit); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(cfg.File)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer(
		"  # - telegram   #", "  - telegram   #", "  # - discord    #", "  - discord    #", "language: en", "language: pl", "keep_messages_days: 60", "keep_messages_days: 30",
		"telegram_api_id: 0", "telegram_api_id: 1234567", `telegram_api_hash: ""`, `telegram_api_hash: "`+testHash+`"`,
	).Replace(Example)
	if string(raw) != want {
		t.Errorf("got\n%s", raw)
	}
	if Language(cfg.File) != "pl" {
		t.Error("the language wasn't found")
	}
	if info, err := os.Stat(cfg.File); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("others can read it: %v %v", info, err)
	}
	if left, _ := os.ReadDir(filepath.Dir(cfg.File)); len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
}

func TestChangesFitTheWayTheFileIsWritten(t *testing.T) {
	telegram := "telegram_api_id: 1234567\ntelegram_api_hash: \"" + testHash + "\"\n"
	for in, want := range map[string]string{
		"networks: [whatsapp]":                                              "networks: [whatsapp, telegram]\n" + telegram,
		"networks: [ whatsapp, discord ] # mine\n":                          "networks: [ whatsapp, discord, telegram ] # mine\n" + telegram,
		"networks:\n- whatsapp":                                             "networks:\n- whatsapp\n- telegram\n" + telegram,
		"networks:\n- whatsapp\n  # - telegram\n":                           "networks:\n- whatsapp\n- telegram\n  # - telegram\n" + telegram,
		"networks:\n    - whatsapp # a\n\n# next\ntelegram_api_id: 5 # x\n": "networks:\n    - whatsapp # a\n    - telegram\n\n# next\ntelegram_api_id: 1234567 # x\ntelegram_api_hash: \"" + testHash + "\"\n",
		"telegram_api_hash: 'a#b'   # old\r\nnetworks:\r\n  - whatsapp\r\n": "telegram_api_hash: \"" + testHash + "\"   # old\r\nnetworks:\r\n  - whatsapp\r\n  - telegram\ntelegram_api_id: 1234567\n",
		"networks:\n  - whatsapp\n  - telegram\n" + telegram:                "networks:\n  - whatsapp\n  - telegram\n" + telegram, // by hand, before the restart
	} {
		cfg := loadText(t, in)
		if err := cfg.Change(turnOn("telegram")); err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if raw, _ := os.ReadFile(cfg.File); string(raw) != want {
			t.Errorf("%q became\n%q, want\n%q", in, raw, want)
		}
	}
}

func TestAFileThatCannotBeChangedStaysAsItIs(t *testing.T) {
	odd := "{networks: [whatsapp], language: en}\n"
	cfg := loadText(t, odd)
	if err := cfg.Change(func(c *Config) { c.Language = "pl" }); err == nil || !strings.Contains(err.Error(), "by hand") || !strings.Contains(err.Error(), cfg.File) {
		t.Errorf("got %v", err)
	}
	if raw, _ := os.ReadFile(cfg.File); string(raw) != odd {
		t.Errorf("became %q", raw)
	}
	// A mistake made since the start isn't covered up.
	if err := os.WriteFile(cfg.File, []byte("networks: [icq]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Change(func(c *Config) { c.Language = "pl" }); err == nil || !strings.Contains(err.Error(), "icq") {
		t.Errorf("got %v", err)
	}
}

func TestChangeFollowsALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need special rights")
	}
	cfg := loadText(t, Example)
	link := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.Symlink(cfg.File, link); err != nil {
		t.Fatal(err)
	}
	linked, err := Load(link, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = linked.Change(func(c *Config) { c.Language = "pl" }); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 || Language(cfg.File) != "pl" {
		t.Errorf("%v %v", info, err)
	}
}

func TestUnknownLanguage(t *testing.T) {
	if _, err := Parse([]byte("networks: [whatsapp]\nlanguage: de")); err == nil || !strings.Contains(err.Error(), "de") {
		t.Errorf("got %v", err)
	}
	if got := Language(filepath.Join(t.TempDir(), "none")); got != "en" {
		t.Errorf("got %q", got)
	}
}

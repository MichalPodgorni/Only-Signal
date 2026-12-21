package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFirstStartWritesTheSettingsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "config.yaml")
	for range 2 { // the second time it exists
		cfg, err := Load(path, "/data")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.DataDir != "/data" || cfg.Listen != "127.0.0.1:8377" || len(cfg.Networks) != 3 {
			t.Fatalf("%+v", cfg)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 { // it may hold the Telegram key
		t.Errorf("others can read it: %v", info.Mode())
	}
}

func TestMistakesNameTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	for _, bad := range []string{"networks: [icq]", "networks: {", "networks: [whatsapp]\ncall_server: ftp://x"} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path, ""); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// Anything left out keeps its default, and the file is never rewritten.
	if err := os.WriteFile(path, []byte("networks: [whatsapp]"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, "")
	if err != nil || cfg.SignalCLI != "signal-cli" || cfg.LogLevel != "warn" || len(cfg.Networks) != 1 {
		t.Fatalf("%+v, %v", cfg, err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "networks: [whatsapp]" {
		t.Errorf("the file was changed to %q", raw)
	}
}

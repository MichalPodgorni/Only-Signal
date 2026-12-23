// Package config holds the few settings a user may want to change.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"

	"only-signal/internal/i18n"
)

// AllNetworks lists every network the bridge can carry, in display order.
var AllNetworks = []string{"whatsapp", "messenger", "instagram", "telegram", "discord"}

type Config struct {
	// Networks to start. Anything not listed is never contacted.
	Networks []string `yaml:"networks"`
	// SignalCLI is the signal-cli executable (a name on PATH or a full path).
	SignalCLI string `yaml:"signal_cli"`
	// Listen is the address of the local control panel. Loopback only.
	Listen string `yaml:"listen"`
	// CallServer is a Jitsi-compatible server used for browser call links.
	CallServer string `yaml:"call_server"`
	// Telegram needs a personal API key from https://my.telegram.org/apps
	TelegramAPIID   int    `yaml:"telegram_api_id"`
	TelegramAPIHash string `yaml:"telegram_api_hash"`
	// DiscordServers lists the servers to bridge. Direct messages always are.
	DiscordServers []string `yaml:"discord_servers"`
	LogLevel       string   `yaml:"log_level"`
	// KeepMessagesDays is how long messages are remembered, 0 for forever.
	KeepMessagesDays int `yaml:"keep_messages_days"`
	// Language is what the bot, the panel and the command line speak.
	Language string `yaml:"language"`

	DataDir string `yaml:"-"`
	// File is where these settings came from.
	File string `yaml:"-"`
}

const Example = `# only-signal settings. Restart the bridge after changing this file.

# Networks to bridge. Remove a line and that network is never contacted.
networks:
  - whatsapp
  - messenger
  - instagram
  # - telegram   # also needs the two telegram_ values below
  # - discord    # Discord bans some accounts for this, see the README

# Language of the bot, the control panel and the command line: en or pl.
language: en

# signal-cli program (a name on your PATH, or a full path). On Windows, leave this
# as it is to use the copy that only-signal downloads.
signal_cli: signal-cli

# Address of the local control panel. Only loopback addresses are accepted.
listen: 127.0.0.1:8377

# Server for the browser call links made by /call. Any Jitsi Meet server works.
# The public one may ask the person who starts a call to sign in.
call_server: https://meet.jit.si

# Your own key from https://my.telegram.org/apps (only for telegram).
telegram_api_id: 0
telegram_api_hash: ""

# Discord servers to bridge as well as your direct messages. Every active channel
# becomes a Signal group, so start with none. In Discord, switch on Developer Mode,
# then right-click a server and choose Copy Server ID. Keep the quotes.
discord_servers: []
#  - "123456789012345678"

# After how many days to delete what is stored about a message, in all networks: at
# least 7, or 0 to keep everything. Signal and the original apps keep their messages.
keep_messages_days: 60

# error, warn, info or debug. info and debug can write phone numbers to the log.
log_level: warn
`

// Fewer days would get in the way of answering, and more is as good as forever.
const (
	MinKeepDays = 7
	MaxKeepDays = 3650
)

func CanKeep(days int) bool { return days == 0 || days >= MinKeepDays && days <= MaxKeepDays }

func DefaultDirs() (configFile, dataDir string, err error) {
	cfg, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if runtime.GOOS == "windows" {
		// The local folder: the other one may be copied between computers.
		if data, err = os.UserCacheDir(); err != nil {
			return "", "", err
		}
	} else if data == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(cfg, "only-signal", "config.yaml"), filepath.Join(data, "only-signal"), nil
}

// Load reads the config file, writing the commented example on first run.
func Load(path, dataDir string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		raw = []byte(Example)
		err = os.WriteFile(path, raw, 0o600)
	}
	if err != nil {
		return nil, err
	}
	cfg, err := Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	cfg.DataDir, cfg.File = dataDir, path
	return cfg, nil
}

// Language finds out how to talk about everything else, such as a mistake in the file.
func Language(path string) string {
	var cfg Config
	raw, err := os.ReadFile(path)
	if err != nil || yaml.Unmarshal(raw, &cfg) != nil || !slices.Contains(i18n.Languages, cfg.Language) {
		return i18n.Languages[0]
	}
	return cfg.Language
}

func Parse(raw []byte) (*Config, error) {
	cfg := &Config{}
	if err := yaml.Unmarshal([]byte(Example), cfg); err != nil {
		return nil, err
	}
	cfg.Networks = nil
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, err
	}
	if len(cfg.Networks) == 0 {
		return nil, i18n.Error("networks: list at least one network")
	}
	for i, n := range cfg.Networks {
		if slices.Contains(cfg.Networks[:i], n) {
			return nil, i18n.Errorf("networks: %s is listed twice", n)
		}
		if !slices.Contains(AllNetworks, n) {
			return nil, i18n.Errorf("networks: unknown network %q (choose from %v)", n, AllNetworks)
		}
	}
	if slices.Contains(cfg.Networks, "telegram") && (cfg.TelegramAPIID == 0 || cfg.TelegramAPIHash == "") {
		return nil, i18n.Error("telegram needs telegram_api_id and telegram_api_hash from https://my.telegram.org/apps")
	}
	for _, s := range cfg.DiscordServers {
		if _, err := strconv.ParseUint(s, 10, 64); err != nil {
			return nil, i18n.Errorf("discord_servers: %q is not a server ID (a long number)", s)
		}
	}
	u, err := url.Parse(cfg.CallServer)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, i18n.Error("call_server: must be an https:// address")
	}
	if !CanKeep(cfg.KeepMessagesDays) {
		return nil, i18n.Errorf("keep_messages_days: must be 0 or from %d to %d", MinKeepDays, MaxKeepDays)
	}
	if !slices.Contains(i18n.Languages, cfg.Language) {
		return nil, i18n.Errorf("language: %q is not one of %v", cfg.Language, i18n.Languages)
	}
	return cfg, nil
}

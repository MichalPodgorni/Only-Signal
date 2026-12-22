package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v4"
	"go.mau.fi/mautrix-telegram/pkg/gotd/telegram"
	"go.mau.fi/mautrix-telegram/pkg/gotd/telegram/auth/qrlogin"
	"go.mau.fi/mautrix-telegram/pkg/gotd/tgerr"

	"only-signal/internal/config"
	"only-signal/internal/i18n"
)

// switchedOn are the networks in the settings, which the panel can add to.
func (a *App) switchedOn() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.Config.Networks)
}

// prepared are the networks from the settings that can be started.
func (a *App) prepared() (networks []*network) {
	for _, name := range a.switchedOn() {
		if n := a.network(name); n != nil {
			networks = append(networks, n)
		}
	}
	return networks
}

// changeSettings does the same to the settings file and to the settings in use.
func (a *App) changeSettings(edit func(*config.Config)) error {
	a.changing.Lock()
	defer a.changing.Unlock()
	if err := a.Config.Change(edit); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	edit(a.Config)
	return nil
}

func (a *App) setLanguage(language string) error {
	if !slices.Contains(i18n.Languages, language) {
		return i18n.Errorf("language: %q is not one of %v", language, i18n.Languages)
	}
	if err := a.changeSettings(func(c *config.Config) { c.Language = language }); err != nil {
		return err
	}
	i18n.Set(language)
	return nil
}

// addNetworks prepares the networks in the settings file. One that the panel has turned
// on in the meantime is there already.
func (a *App) addNetworks(ctx context.Context) error {
	a.starting.Lock()
	defer a.starting.Unlock()
	for _, name := range a.switchedOn() {
		if a.network(name) != nil {
			continue
		}
		connector, overrides := a.connectorFor(name)
		if err := a.addNetwork(ctx, name, connector, overrides); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// turnOn adds a network to the settings file and starts it. Nothing can be written to it
// before an account is connected. The key is only for Telegram.
func (a *App) turnOn(ctx context.Context, name, keyID, keyHash string) error {
	if !slices.Contains(config.AllNetworks, name) {
		return i18n.Errorf("networks: unknown network %q (choose from %v)", name, config.AllNetworks)
	}
	add := func(c *config.Config) {
		if !slices.Contains(c.Networks, name) {
			c.Networks = append(c.Networks, name)
		}
	}
	if name == "telegram" {
		id, hash, err := cleanTelegramKey(keyID, keyHash)
		if err != nil {
			return err
		}
		if err = a.checkTelegramKey(ctx, id, hash); err != nil {
			return err
		}
		network := add
		add = func(c *config.Config) {
			network(c)
			c.TelegramAPIID, c.TelegramAPIHash = id, hash
		}
	}
	a.starting.Lock()
	defer a.starting.Unlock()
	if a.network(name) != nil {
		return nil // pressed twice
	}
	if err := a.changeSettings(add); err != nil {
		return err
	}
	connector, overrides := a.connectorFor(name)
	if err := a.addNetwork(ctx, name, connector, overrides); err != nil {
		return fmt.Errorf("%s: %w", DisplayNames[name], err)
	}
	if a.isStarted() { // or else it starts along with the others
		a.startNetwork(ctx, a.network(name))
	}
	return nil
}

var telegramHash = regexp.MustCompile(`^[0-9a-f]{32}$`)

func cleanTelegramKey(id, hash string) (int, string, error) {
	number, err := strconv.ParseInt(strings.TrimSpace(id), 10, 32)
	if err != nil || number <= 0 {
		return 0, "", i18n.Error("the App api_id is a number, such as 1234567")
	}
	hash = strings.ToLower(strings.TrimSpace(hash))
	if !telegramHash.MatchString(hash) {
		return 0, "", i18n.Error("the App api_hash has 32 characters, only digits and the letters a to f")
	}
	return int(number), hash, nil
}

// checkTelegramKey asks Telegram for a QR code to log in with, which it only gives to
// programs it knows. Otherwise a typing mistake would only come out much later.
func checkTelegramKey(ctx context.Context, id int, hash string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := telegram.NewClient(id, hash, telegram.Options{
		NoUpdates: true,
		ReconnectionBackoff: func() backoff.BackOff {
			return backoff.WithMaxRetries(backoff.NewConstantBackOff(time.Second), 2)
		},
	})
	known := false
	err := client.Run(ctx, func(ctx context.Context) error {
		_, err := client.QR().Export(ctx)
		// Telegram may send people to another one of its servers, but only with a good key.
		known = err == nil || errors.As(err, new(*qrlogin.MigrationNeededError))
		return err
	})
	switch {
	case known:
		return nil
	case tgerr.Is(err, "API_ID_INVALID", "CONNECTION_API_ID_INVALID"):
		return i18n.Error("Telegram doesn't know this key. Copy the api_id and the api_hash again")
	case err == nil:
		err = context.Canceled
	}
	return i18n.Errorf("couldn't check the key with Telegram: %w", err)
}

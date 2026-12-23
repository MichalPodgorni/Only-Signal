package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"only-signal/internal/config"
	"only-signal/internal/i18n"
)

const day = 24 * time.Hour

// The engine goes on from the newest message of a chat when it catches up. Without one, it
// would lose what was written in the meantime, or bring old messages again. So that one
// stays, with all its parts. Reactions go along with their message.
const forgetMessages = `
	DELETE FROM message WHERE timestamp < $1 AND id <> (
		SELECT newest.id FROM message newest
		WHERE newest.bridge_id = message.bridge_id AND newest.room_id = message.room_id AND newest.room_receiver = message.room_receiver
		ORDER BY newest.timestamp DESC, newest.id DESC, newest.part_id DESC LIMIT 1
	)`

// WhatsApp sends older messages along when an account is connected, and its library keeps them.
const forgetHistory = `DELETE FROM whatsapp_history_sync_message WHERE timestamp < $1`

// keepDays is for how long messages are remembered, in all networks. 0 means forever.
func (a *App) keepDays() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Config.KeepMessagesDays
}

func (a *App) setKeepDays(ctx context.Context, typed string) error {
	days, err := strconv.Atoi(typed)
	if err != nil || !config.CanKeep(days) {
		return i18n.Errorf("keep_messages_days: must be 0 or from %d to %d", config.MinKeepDays, config.MaxKeepDays)
	}
	if err = a.changeSettings(func(c *config.Config) { c.KeepMessagesDays = days }); err != nil {
		return err
	}
	a.forgetOld(ctx, time.Now())
	return nil
}

// forgetOld deletes what is stored about old messages. Signal and the original apps keep theirs.
func (a *App) forgetOld(ctx context.Context, now time.Time) {
	notes, days := 90*day, a.keepDays()
	if days > 0 {
		keep := time.Duration(days) * day
		notes = min(notes, keep)
		for _, n := range a.prepared() {
			if err := n.forget(ctx, now.Add(-keep)); err != nil {
				a.Log.Err(err).Str("network", n.name).Msg("Failed to delete old messages")
			}
		}
	}
	if err := a.Hub.Store.Prune(ctx, notes); err != nil {
		a.Log.Err(err).Msg("Failed to clean up the database")
	}
}

func (n *network) forget(ctx context.Context, before time.Time) error {
	var errs []error
	for _, one := range []struct {
		table, query string
		before       int64
	}{
		{"message", forgetMessages, before.UnixNano()},
		{"whatsapp_history_sync_message", forgetHistory, before.Unix()},
	} {
		// A network that has never been started has no tables yet.
		var found int
		err := n.bridge.DB.QueryRow(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = $1`, one.table).Scan(&found)
		if err == nil && found > 0 {
			_, err = n.bridge.DB.Exec(ctx, one.query, one.before)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", one.table, err))
		}
	}
	return errors.Join(errs...)
}

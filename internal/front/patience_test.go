package front

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"only-signal/internal/signalcli"
)

// downUntil is a signal-cli that isn't running at first.
type downUntil struct{ up time.Time }

func (d downUntil) Call(_ context.Context, method string, _ map[string]any, result any) error {
	if time.Now().Before(d.up) {
		return signalcli.ErrNotRunning
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal([]byte(`{"groupId":"g","timestamp":7,"results":[{"type":"SUCCESS"}]}`), result)
}

// While Signal can't be reached, the first message of a new chat waits as long as any
// other. The clock in here is a fake one, so this takes no time.
func TestNewChatsWaitAsLongAsOthers(t *testing.T) {
	for minutes, arrives := range map[int]bool{12: true, 40: false} {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			store, err := OpenStore(filepath.Join(dir, "test.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			media, err := NewMedia(dir, dir)
			if err != nil {
				t.Fatal(err)
			}
			h := &Hub{Store: store, Media: media, Signal: downUntil{time.Now().Add(time.Duration(minutes) * time.Minute)}}
			h.SetIdentity(signalcli.Account{Number: "+100"}, "owner")
			ctx := context.Background()
			if err = store.PutRoom(ctx, &Room{ID: "!a:signal", Network: "whatsapp", Name: "Anna"}); err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			_, err = h.sendToRoom(ctx, "!a:signal", map[string]any{"message": "hi"})
			took := time.Since(started)
			if arrives && err != nil || !arrives && (err == nil || took > sendPatience+time.Minute) {
				t.Errorf("down for %d minutes: %v after %s", minutes, err, took)
			}
			time.Sleep(time.Minute) // lets what runs in the background finish
		})
	}
}

func TestWrittenAt(t *testing.T) {
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.Local)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{now, ""},
		{now.Add(-9 * time.Minute), ""},
		{now.Add(time.Hour), ""}, // their clock is wrong
		{time.Time{}, ""},
		{time.UnixMilli(0), ""},
		{now.Add(-2 * time.Hour), "06:00"},
		{now.Add(-9 * time.Hour), "Sat 19 Dec 23:00"},
		{now.Add(-9 * time.Hour).UTC(), "Sat 19 Dec 23:00"},
		{now.AddDate(-1, 0, 0), "Sat 20 Dec 08:00"},
	} {
		if got := writtenAt(c.at, now); got != c.want {
			t.Errorf("%s: %q, want %q", c.at, got, c.want)
		}
	}
}

package front

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"maunium.net/go/mautrix/id"

	"only-signal/internal/signalcli"
)

// strictSignal counts like Signal's server does when it can see who sends: 60 messages
// at once, and then one a second.
type strictSignal struct {
	mu       sync.Mutex
	level    float64
	last     time.Time
	accepted int
	refused  int
}

func (s *strictSignal) Call(_ context.Context, method string, _ map[string]any, result any) error {
	if method != "send" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.level, s.last = max(0, s.level-now.Sub(s.last).Seconds()), now
	if s.level+1 > 60 {
		s.refused++
		return &signalcli.RPCError{Code: signalcli.CodeRateLimit, Message: "Failed to send message due to rate limiting",
			Data: json.RawMessage(`{"response":{"timestamp":1,"results":[{"type":"RATE_LIMIT_FAILURE","retryAfterSeconds":1}]}}`)}
	}
	s.level++
	s.accepted++
	return json.Unmarshal([]byte(`{"timestamp":7,"results":[{"type":"SUCCESS"}]}`), result)
}

// After a night with the computer off, many chats have a lot to catch up on at the same
// time. Asking again and again is what makes Signal suspicious of an account.
func TestSlowsDownWhenSignalAsks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		store, err := OpenStore(filepath.Join(dir, "test.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		signal := &strictSignal{last: time.Now()}
		h := &Hub{Store: store, Signal: signal}
		h.SetIdentity(signalcli.Account{Number: "+100"}, "owner")
		ctx := context.Background()
		started := time.Now()
		var wg sync.WaitGroup
		for chat := range 10 {
			room := id.RoomID(fmt.Sprintf("!%d:signal", chat))
			if err := store.PutRoom(ctx, &Room{ID: room, Network: "whatsapp", GroupID: fmt.Sprint("g", chat)}); err != nil {
				t.Fatal(err)
			}
			wg.Go(func() {
				for range 30 {
					if _, err := h.sendToRoom(ctx, room, map[string]any{"message": "hi"}); err != nil {
						t.Error(err)
					}
				}
			})
		}
		wg.Wait()
		took := time.Since(started)
		t.Logf("%d messages in %s, %d refused", signal.accepted, took.Round(time.Second), signal.refused)
		if signal.accepted != 300 || took > 8*time.Minute {
			t.Errorf("%d of 300 messages in %s", signal.accepted, took)
		}
		if signal.refused > 30 {
			t.Errorf("asked %d times too often", signal.refused)
		}
		time.Sleep(20 * time.Minute)
		// Later on it is as quick as before.
		for range 60 {
			if err := h.sendLimit.wait(ctx); err != nil {
				t.Fatal(err)
			}
		}
		started = time.Now()
		for range 20 {
			_ = h.sendLimit.wait(ctx)
		}
		if took := time.Since(started); took > 2*time.Second {
			t.Errorf("still slow: 20 messages take %s", took)
		}
	})
}

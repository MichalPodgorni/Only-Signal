package signalcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// The test binary doubles as a stand-in for signal-cli.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_SIGNAL_CLI") == "" {
		os.Exit(m.Run())
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var req struct {
			ID     string         `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &req) != nil {
			continue
		}
		switch req.Method {
		case "hang":
			time.Sleep(time.Hour)
		case "crash":
			os.Exit(3)
		case "give up": // what it prints when Signal no longer accepts its version
			fmt.Fprint(os.Stderr, "INFO  Thing - all is well\nERROR SignalAccountFiles - Failed to load +48123456789: signal-cli version is too old for the Signal-Server, please update. (IOException)\n\tat org.example.Thing\nFailed to load local accounts file\n")
			os.Exit(3)
		case "fail":
			fmt.Printf(`{"jsonrpc":"2.0","error":{"code":-1,"message":"nope","data":null},"id":%q}`+"\n", req.ID)
		default:
			// A message always arrives before the reply, to prove neither blocks the other.
			fmt.Println(`{"jsonrpc":"2.0","method":"receive","params":{"envelope":{"sourceNumber":null,"sourceUuid":"u1","timestamp":5,"dataMessage":{"timestamp":5,"message":"hi"}},"account":"+1"}}`)
			fmt.Println("not json")
			fmt.Printf(`{"jsonrpc":"2.0","result":{"timestamp":999},"id":%q}`+"\n", req.ID)
		}
	}
	os.Exit(0)
}

func start(t *testing.T, onMessage func(*Client, *Envelope), change ...func(*Client)) *Client {
	t.Setenv("FAKE_SIGNAL_CLI", "1")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	up := make(chan struct{}, 8)
	c := &Client{Command: []string{self}, ConfigDir: t.TempDir(), Log: zerolog.Nop(), OnStart: func() { up <- struct{}{} }}
	c.OnMessage = func(_ string, env *Envelope) { onMessage(c, env) }
	for _, fn := range change {
		fn(c)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	<-up
	return c
}

func TestCallInsideMessageHandler(t *testing.T) {
	got := make(chan int64, 8)
	first := true
	c := start(t, func(c *Client, env *Envelope) {
		if !first {
			return
		}
		first = false
		var res struct{ Timestamp int64 }
		if err := c.Call(context.Background(), "send", nil, &res); err != nil {
			t.Error(err)
		}
		got <- res.Timestamp + env.Timestamp
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Call(ctx, "send", map[string]any{"message": "x"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case v := <-got:
		if v != 1004 {
			t.Fatalf("got %d", v)
		}
	case <-ctx.Done():
		t.Fatal("handler deadlocked")
	}
}

func TestErrorsAndRestart(t *testing.T) {
	c := start(t, func(*Client, *Envelope) {})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var rpcErr *RPCError
	if err := c.Call(ctx, "fail", nil, nil); !errors.As(err, &rpcErr) || rpcErr.Message != "nope" {
		t.Fatalf("got %v", err)
	}
	if err := c.Call(ctx, "crash", nil, nil); err == nil {
		t.Fatal("a crash must fail the pending call")
	}
	for c.Call(ctx, "send", nil, nil) != nil {
		if ctx.Err() != nil {
			t.Fatal("did not restart")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestHangingIsNoticed(t *testing.T) {
	c := start(t, func(*Client, *Envelope) {}, func(c *Client) { c.beat, c.patience = 20*time.Millisecond, 500*time.Millisecond })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.Call(ctx, "hang", nil, nil); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("got %v", err)
	}
	for c.Call(ctx, "send", nil, nil) != nil {
		if ctx.Err() != nil {
			t.Fatal("did not restart")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAnsweringIsNotHanging(t *testing.T) {
	starts := make(chan struct{}, 8)
	start(t, func(*Client, *Envelope) {}, func(c *Client) {
		up := c.OnStart
		c.OnStart = func() { starts <- struct{}{}; up() }
		c.beat, c.patience = time.Millisecond, 5*time.Second
	})
	<-starts
	select {
	case <-starts:
		t.Fatal("a working signal-cli was restarted")
	case <-time.After(500 * time.Millisecond):
	}
}

func TestRestart(t *testing.T) {
	starts := make(chan struct{}, 8)
	c := start(t, func(*Client, *Envelope) {}, func(c *Client) {
		up := c.OnStart
		c.OnStart = func() { starts <- struct{}{}; up() }
	})
	<-starts
	c.Restart()
	select {
	case <-starts:
	case <-time.After(10 * time.Second):
		t.Fatal("it didn't start again")
	}
	if err := c.LastError(); err != nil {
		t.Fatalf("it was asked for, so it is no fault: %v", err)
	}
}

// An exit code alone helps nobody. What signal-cli said last does.
func TestFailureIsExplained(t *testing.T) {
	c := start(t, func(*Client, *Envelope) {})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = c.Call(ctx, "give up", nil, nil)
	for c.LastError() == nil {
		if ctx.Err() != nil {
			t.Fatal("no error was kept")
		}
		time.Sleep(time.Millisecond)
	}
	said := c.LastError().Error()
	for _, want := range []string{"exit status 3", "version is too old", "Failed to load local accounts file"} {
		if !strings.Contains(said, want) {
			t.Errorf("%q leaves out %q", said, want)
		}
	}
	for _, not := range []string{"48123456789", "all is well", "org.example"} {
		if strings.Contains(said, not) {
			t.Errorf("%q contains %q", said, not)
		}
	}
}

// After a start, messages wait until the bridge is ready, and that takes answers from
// signal-cli. If it crashes before then, it must still be started again.
func TestCrashWhileAMessageWaits(t *testing.T) {
	ready, handled := make(chan struct{}), make(chan int64, 8)
	c := start(t, func(_ *Client, env *Envelope) { <-ready; handled <- env.Timestamp })
	release := sync.OnceFunc(func() { close(ready) })
	defer release() // or a failed test would never end
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Call(ctx, "send", nil, nil); err != nil { // brings a message, which now waits
		t.Fatal(err)
	}
	_ = c.Call(ctx, "crash", nil, nil)
	for c.Call(ctx, "send", nil, nil) != nil {
		if ctx.Err() != nil {
			t.Fatal("signal-cli was never started again")
		}
		time.Sleep(20 * time.Millisecond)
	}
	release()
	for range 2 {
		select {
		case <-handled:
		case <-ctx.Done():
			t.Fatal("a message got lost in the restart")
		}
	}
}

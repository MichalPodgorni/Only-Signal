// Package signalcli runs signal-cli as a child process and talks JSON-RPC to it
// over stdin/stdout, so no port is opened that other local users could reach.
package signalcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"only-signal/internal/i18n"
)

type Envelope struct {
	SourceUUID  string       `json:"sourceUuid"`
	SourceName  string       `json:"sourceName"`
	Timestamp   int64        `json:"timestamp"`
	DataMessage *DataMessage `json:"dataMessage"`
	EditMessage *EditMessage `json:"editMessage"`
}

type EditMessage struct {
	TargetSentTimestamp int64        `json:"targetSentTimestamp"`
	DataMessage         *DataMessage `json:"dataMessage"`
}

type DataMessage struct {
	Timestamp    int64        `json:"timestamp"`
	Message      string       `json:"message"`
	Reaction     *Reaction    `json:"reaction"`
	Quote        *Quote       `json:"quote"`
	Attachments  []Attachment `json:"attachments"`
	ViewOnce     bool         `json:"viewOnce"`
	Sticker      *struct{}    `json:"sticker"`
	Contacts     []Contact    `json:"contacts"`
	PollCreate   *struct{}    `json:"pollCreate"`
	RemoteDelete *struct {
		TargetTimestamp int64 `json:"targetTimestamp"`
		Timestamp       int64 `json:"timestamp"`
	} `json:"remoteDelete"`
	GroupInfo *struct {
		GroupID string `json:"groupId"`
		Type    string `json:"type"`
	} `json:"groupInfo"`
}

type Reaction struct {
	Emoji               string `json:"emoji"`
	TargetAuthorUUID    string `json:"targetAuthorUuid"`
	TargetSentTimestamp int64  `json:"targetSentTimestamp"`
	IsRemove            bool   `json:"isRemove"`
}

type Quote struct {
	ID         int64  `json:"id"`
	AuthorUUID string `json:"authorUuid"`
}

// Contact is a contact card.
type Contact struct {
	Name struct {
		Given    string `json:"given"`
		Middle   string `json:"middle"`
		Family   string `json:"family"`
		Nickname string `json:"nickname"`
	} `json:"name"`
	Organization string `json:"organization"`
	Phone        []struct {
		Value string `json:"value"`
	} `json:"phone"`
}

type Attachment struct {
	ID          string `json:"id"`
	ContentType string `json:"contentType"`
	Filename    string `json:"filename"`
	Size        int64  `json:"size"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	IsVoiceNote bool   `json:"isVoiceNote"`
}

type Account struct {
	Number string `json:"number"`
	ACI    string `json:"aci"`
}

// ID is the value signal-cli expects in the "account" parameter.
func (a Account) ID() string {
	if a.Number != "" {
		return a.Number
	}
	return a.ACI
}

type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (e *RPCError) Error() string { return e.Message }

// ErrNotRunning is returned while signal-cli is (re)starting.
var ErrNotRunning = i18n.Error("signal-cli is not running")

// ErrInterrupted is returned when signal-cli stopped before answering, so nobody
// knows whether it did what was asked.
var ErrInterrupted = i18n.Error("signal-cli stopped before answering")

// Error codes of signal-cli that are worth telling apart.
const (
	CodeIO        = -3
	CodeUntrusted = -4
	CodeRateLimit = -5
)

type response struct {
	Result json.RawMessage
	Error  error
}

type Client struct {
	Command   []string // the program, and any arguments that go first
	ConfigDir string
	Log       zerolog.Logger
	// OnMessage is called in order, from one goroutine.
	OnMessage func(account string, env *Envelope)
	// OnStart is called each time signal-cli is up.
	OnStart func()

	// beat is how often to check that signal-cli still answers, and patience how long
	// it may take. Zero means the defaults.
	beat, patience time.Duration

	writing sync.Mutex // held while writing to stdin, never together with a wait for mu
	mu      sync.Mutex
	stdin   io.WriteCloser
	nextID  int64
	pending map[string]chan response
	lastErr error
	restart func() // ends the signal-cli that runs now, nil if none does
}

// LastError explains why signal-cli is not running, if it isn't.
func (c *Client) LastError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

// Restart ends signal-cli, if it runs, and has Run start it again straight away.
func (c *Client) Restart() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.restart != nil {
		c.restart()
	}
}

// Run keeps signal-cli alive until ctx ends.
func (c *Client) Run(ctx context.Context) {
	// Messages are handled off the read loop: handling one usually means making
	// another RPC call, whose reply arrives on that same loop. The queue has no limit,
	// as a full one would block that loop. It outlives signal-cli, as messages may be
	// waiting for the next one to start.
	queue := newQueue()
	var handling sync.WaitGroup
	handling.Go(func() {
		for in, ok := queue.pop(); ok; in, ok = queue.pop() {
			if c.OnMessage != nil {
				c.OnMessage(in.account, in.env)
			}
		}
	})
	defer handling.Wait()
	defer queue.close()
	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		err := c.runOnce(ctx, queue)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errRestart) {
			continue
		}
		if err == nil {
			err = i18n.Error("signal-cli stopped")
		}
		c.mu.Lock()
		c.lastErr = err
		c.mu.Unlock()
		c.Log.Error().Err(err).Msg("signal-cli stopped, restarting")
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

var (
	// errHung means signal-cli was running but no longer did anything.
	errHung = i18n.Error("signal-cli stopped responding")
	// errRestart means it was ended on purpose, by Restart.
	errRestart = errors.New("signal-cli is restarting")
)

// watch returns once signal-cli stops answering, or ctx ends. A crash is noticed by
// itself, but a program that hangs would leave every message waiting for ever.
func (c *Client) watch(ctx context.Context) error {
	beat, patience := c.beat, c.patience
	if beat == 0 {
		beat = time.Minute
	}
	if patience == 0 {
		patience = 2 * time.Minute
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(beat):
		}
		answered := make(chan struct{})
		go func() { // apart, as writing to a program that doesn't read blocks too
			// Any answer will do, even an error. This one needs no account or network.
			_ = c.Call(ctx, "version", map[string]any{}, nil)
			close(answered)
		}()
		select {
		case <-ctx.Done():
			return nil
		case <-answered:
		case <-time.After(patience):
			return errHung
		}
	}
}

func (c *Client) runOnce(ctx context.Context, queue *queue) error {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	args := append(slices.Clone(c.Command[1:]), "--config", c.ConfigDir, "--scrub-log",
		"jsonRpc", "--ignore-stories", "--ignore-stickers", "--ignore-avatars")
	cmd := exec.CommandContext(ctx, c.Command[0], args...)
	cmd.WaitDelay = 10 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	// Killing it outright could damage its encryption state.
	stopGently(cmd, stdin)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	said := &lineLogger{log: c.Log}
	cmd.Stderr = said
	if err = cmd.Start(); err != nil {
		return err
	}
	if err = endWithUs(cmd); err != nil {
		c.Log.Warn().Err(err).Msg("signal-cli may keep running if only-signal crashes")
	}
	c.mu.Lock()
	c.stdin, c.pending = stdin, map[string]chan response{}
	c.restart = func() { stop(errRestart) }
	c.mu.Unlock()
	if c.OnStart != nil {
		go c.OnStart()
	}

	var watching sync.WaitGroup
	watching.Go(func() {
		if err := c.watch(ctx); err != nil {
			stop(err) // asks it to end, and kills it if it doesn't within WaitDelay
		}
	})

	rd := bufio.NewReaderSize(stdout, 1<<16)
	var readErr error
	for {
		line, err := rd.ReadBytes('\n')
		if len(line) > 1 {
			if account, env := c.handleLine(line); env != nil {
				queue.push(incoming{account, env})
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				readErr = err
			}
			break
		}
	}
	c.mu.Lock()
	for _, ch := range c.pending {
		ch <- response{Error: ErrInterrupted}
	}
	c.stdin, c.pending, c.restart = nil, nil, nil
	c.mu.Unlock()
	waitErr := cmd.Wait()
	onPurpose := context.Cause(ctx)
	stop(nil)
	watching.Wait()
	if onPurpose != nil {
		return onPurpose
	}
	return errors.Join(readErr, said.explain(waitErr))
}

func (c *Client) handleLine(line []byte) (string, *Envelope) {
	var msg struct {
		ID     string          `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Error  *RPCError       `json:"error"`
		Params struct {
			Account  string    `json:"account"`
			Envelope *Envelope `json:"envelope"`
		} `json:"params"`
	}
	if err := json.Unmarshal(line, &msg); err != nil {
		// Never log the line itself: it may contain message text.
		c.Log.Warn().Err(err).Msg("Ignoring unreadable line from signal-cli")
		return "", nil
	}
	if msg.Method == "receive" {
		return msg.Params.Account, msg.Params.Envelope
	}
	c.mu.Lock()
	c.lastErr = nil // it works, which just having started doesn't prove
	ch := c.pending[msg.ID]
	delete(c.pending, msg.ID)
	c.mu.Unlock()
	if ch != nil {
		resp := response{Result: msg.Result}
		if msg.Error != nil {
			resp.Error = msg.Error
		}
		ch <- resp
	}
	return "", nil
}

// Call makes one request. result may be nil.
func (c *Client) Call(ctx context.Context, method string, params map[string]any, result any) error {
	ch := make(chan response, 1)
	c.mu.Lock()
	if c.stdin == nil {
		c.mu.Unlock()
		return ErrNotRunning
	}
	c.nextID++
	id := strconv.FormatInt(c.nextID, 10)
	stdin := c.stdin
	c.pending[id] = ch
	c.mu.Unlock()
	req, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err == nil {
		c.writing.Lock()
		_, err = stdin.Write(append(req, '\n'))
		c.writing.Unlock()
		if err != nil {
			err = errors.Join(ErrInterrupted, err)
		}
	}
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("signal-cli %s: %w", method, err)
	}
	select {
	case resp := <-ch:
		if resp.Error != nil {
			return fmt.Errorf("signal-cli %s: %w", method, resp.Error)
		}
		if result == nil || len(resp.Result) == 0 {
			return nil
		}
		return json.Unmarshal(resp.Result, result)
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

type incoming struct {
	account string
	env     *Envelope
}

type queue struct {
	mu     sync.Mutex
	more   *sync.Cond
	items  []incoming
	closed bool
}

func newQueue() *queue {
	q := &queue{}
	q.more = sync.NewCond(&q.mu)
	return q
}

func (q *queue) push(in incoming) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append(q.items, in)
	q.more.Signal()
}

func (q *queue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.more.Signal()
}

// pop waits for the next item. It returns false once the queue is closed and empty.
func (q *queue) pop() (incoming, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.items) == 0 {
		if q.closed {
			return incoming{}, false
		}
		q.more.Wait()
	}
	in := q.items[0]
	q.items = q.items[1:]
	return in, true
}

// lineLogger passes what signal-cli prints on to the log. It remembers the last lines
// that may explain why signal-cli stopped.
type lineLogger struct {
	log zerolog.Logger
	buf []byte

	mu   sync.Mutex
	last []saidLine
}

type saidLine struct {
	at   time.Time
	text string
}

var (
	routineLine = regexp.MustCompile(`^(\s|$|(INFO|DEBUG|TRACE)\s)`) // a stack trace is indented
	linePrefix  = regexp.MustCompile(`^(WARN|ERROR)\s+\S+ - `)
	phoneNumber = regexp.MustCompile(`\+?[0-9]{6,}`)
)

func (l *lineLogger) remember(line string) {
	if routineLine.MatchString(line) {
		return
	}
	line = phoneNumber.ReplaceAllString(linePrefix.ReplaceAllString(line, ""), "…")
	if runes := []rune(line); len(runes) > 200 {
		line = string(runes[:200]) + "…"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last = append(l.last, saidLine{time.Now(), strings.TrimSpace(line)})
	l.last = l.last[max(0, len(l.last)-2):]
}

// explain adds what signal-cli said just before it stopped, as an exit code alone
// helps nobody.
func (l *lineLogger) explain(err error) error {
	if err == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var why []string
	for _, line := range l.last {
		if time.Since(line.at) < 10*time.Second {
			why = append(why, line.text)
		}
	}
	if len(why) == 0 {
		return err
	}
	return fmt.Errorf("%w: %s", err, strings.Join(why, "; "))
}

func (l *lineLogger) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := indexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		l.log.Info().Str("from", "signal-cli").Msg(string(l.buf[:i]))
		l.remember(string(l.buf[:i]))
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > 1<<16 {
		l.buf = nil
	}
	return len(p), nil
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

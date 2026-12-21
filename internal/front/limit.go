package front

import (
	"context"
	"sync"
	"time"
)

// A bot that sends too much can get a captcha, which stops every chat, so a flood in
// one chat is smoothed out here.
const (
	sendRate  = 20.0 // messages per second, sustained
	sendBurst = 40.0 // messages that may go at once

	// Where Signal's server can see who sends, it lets one account send another this
	// much. Usually it can't see that, and there is no such limit.
	slowRate = 1.0
	slowFor  = 10 * time.Minute
)

type limiter struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
	// slowUntil is in the future after Signal asked the bot to slow down.
	slowUntil time.Time
}

// slowDown makes all chats wait for each other, instead of each of them asking again
// and again.
func (l *limiter) slowDown() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last, l.tokens = time.Now(), 0
	l.slowUntil = l.last.Add(slowFor)
}

// try takes a turn if one is free, or says how long until the next one is.
func (l *limiter) try() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	rate, burst := sendRate, sendBurst
	if now.Before(l.slowUntil) {
		rate, burst = slowRate, 1
	}
	if l.last.IsZero() {
		l.tokens = burst
	} else {
		l.tokens = min(burst, l.tokens+now.Sub(l.last).Seconds()*rate)
	}
	l.last = now
	if l.tokens >= 1 {
		l.tokens--
		return 0
	}
	// Rounded up, or the last wait could end just before the turn comes.
	return time.Duration((1-l.tokens)/rate*float64(time.Second)) + time.Microsecond
}

// take reports whether something unimportant may be sent right now, without waiting.
func (l *limiter) take() bool {
	l.mu.Lock()
	slow := time.Now().Before(l.slowUntil)
	l.mu.Unlock()
	return !slow && l.try() == 0
}

// wait returns once another message may be sent.
func (l *limiter) wait(ctx context.Context) error {
	for {
		pause := l.try()
		if pause == 0 {
			return nil
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

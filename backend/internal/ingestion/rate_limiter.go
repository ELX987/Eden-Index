package ingestion

import (
	"context"
	"sync"
	"time"
)

// RateLimiter is a thread-safe token bucket limiting requests per second, with
// support for a global pause (used when ESI signals error-limit or rate-limit
// exhaustion so that every in-flight worker backs off together).
type RateLimiter struct {
	mu          sync.Mutex
	rate        float64 // tokens per second
	burst       float64
	tokens      float64
	last        time.Time
	pausedUntil time.Time
}

// NewRateLimiter creates a limiter allowing limitPS requests per second.
func NewRateLimiter(limitPS float64) *RateLimiter {
	if limitPS <= 0 {
		limitPS = 1
	}
	burst := limitPS
	if burst < 1 {
		burst = 1
	}
	return &RateLimiter{rate: limitPS, burst: burst, tokens: burst, last: time.Now()}
}

// Wait blocks until a request may be made or ctx is cancelled.
func (rl *RateLimiter) Wait(ctx context.Context) error {
	for {
		rl.mu.Lock()
		now := time.Now()
		if now.Before(rl.pausedUntil) {
			d := rl.pausedUntil.Sub(now)
			rl.mu.Unlock()
			if err := sleepCtx(ctx, d); err != nil {
				return err
			}
			continue
		}
		rl.tokens += now.Sub(rl.last).Seconds() * rl.rate
		if rl.tokens > rl.burst {
			rl.tokens = rl.burst
		}
		rl.last = now
		if rl.tokens >= 1 {
			rl.tokens--
			rl.mu.Unlock()
			return nil
		}
		d := time.Duration((1 - rl.tokens) / rl.rate * float64(time.Second))
		rl.mu.Unlock()
		if err := sleepCtx(ctx, d); err != nil {
			return err
		}
	}
}

// PauseFor stops all requests for at least d.
func (rl *RateLimiter) PauseFor(d time.Duration) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	until := time.Now().Add(d)
	if until.After(rl.pausedUntil) {
		rl.pausedUntil = until
	}
}

// PausedUntil reports the current pause deadline (zero if not paused).
func (rl *RateLimiter) PausedUntil() time.Time {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if time.Now().After(rl.pausedUntil) {
		return time.Time{}
	}
	return rl.pausedUntil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

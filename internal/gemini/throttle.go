package gemini

import (
	"sync"
	"time"
)

const (
	// RateLimitBackoffStart is the first wait after a 429 without Retry-After.
	RateLimitBackoffStart = 5 * time.Minute
	// RateLimitBackoffMax caps the exponential backoff.
	RateLimitBackoffMax = time.Hour
)

// QuotaThrottle tracks HTTP 429 backoff for scheduled quota reads by account ID.
type QuotaThrottle struct {
	mu    sync.Mutex
	state map[string]throttleState
}

type throttleState struct {
	backoff      time.Duration
	blockedUntil time.Time
}

// Wait reports how long a 429 still holds id back; zero means none does.
func (t *QuotaThrottle) Wait(id string, now time.Time) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if until := t.state[id].blockedUntil; until.After(now) {
		return until.Sub(now)
	}
	return 0
}

// ObserveRateLimit records a 429 and returns the wait: Retry-After when the
// server sent one, else 5 minutes doubling up to an hour.
func (t *QuotaThrottle) ObserveRateLimit(id string, now time.Time, e *RateLimitedError) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state == nil {
		t.state = map[string]throttleState{}
	}
	st := t.state[id]
	wait := max(e.RetryAfter, 0)
	if !e.HasRetryAfter {
		wait = RateLimitBackoffStart
		if st.backoff > 0 {
			wait = min(st.backoff*2, RateLimitBackoffMax)
		}
		st.backoff = wait
	}
	if until := now.Add(wait); until.After(st.blockedUntil) {
		st.blockedUntil = until
	}
	t.state[id] = st
	return wait
}

// Succeeded clears the 429 backoff of id after a successful quota read.
func (t *QuotaThrottle) Succeeded(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.state, id)
}

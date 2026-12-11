package ratelimit

import (
	"context"
	"sync"
	"time"
)

// InMemory keeps the buckets in the process. It is the limiter of a
// single-binary deployment, the test fake, and what Redis falls back to.
type InMemory struct {
	limit Limit
	now   func() time.Time

	mu      sync.Mutex
	buckets map[string]bucket
	sweptAt time.Time
}

var _ Limiter = (*InMemory)(nil)

type bucket struct {
	tokens float64
	at     time.Time // when tokens was computed
}

// NewInMemory creates a limiter with one bucket per key. It panics on a
// limit without a positive Rate and Burst.
func NewInMemory(limit Limit) *InMemory {
	limit.mustBeValid()
	return &InMemory{limit: limit, now: time.Now, buckets: map[string]bucket{}}
}

func (m *InMemory) Allow(_ context.Context, key string) (bool, time.Duration) {
	now := m.now()
	burst := float64(m.limit.Burst)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweep(now)

	b, ok := m.buckets[key]
	if !ok {
		b = bucket{tokens: burst, at: now}
	}
	b.tokens = min(burst, b.tokens+max(0, now.Sub(b.at).Seconds())*m.limit.Rate)
	b.at = now

	if b.tokens >= 1 {
		b.tokens--
		m.buckets[key] = b
		return true, 0
	}
	m.buckets[key] = b
	return false, time.Duration((1 - b.tokens) / m.limit.Rate * float64(time.Second))
}

// sweep drops the buckets that have refilled, once per refill time, so the
// map holds only the keys seen lately. Called with mu held.
func (m *InMemory) sweep(now time.Time) {
	idle := m.limit.refillTime()
	if now.Sub(m.sweptAt) < idle {
		return
	}
	m.sweptAt = now
	for key, b := range m.buckets {
		if now.Sub(b.at) >= idle {
			delete(m.buckets, key)
		}
	}
}

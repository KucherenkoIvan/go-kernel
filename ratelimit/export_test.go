package ratelimit

import "time"

// SetClock replaces the limiter's clock.
func (m *InMemory) SetClock(now func() time.Time) { m.now = now }

// Len reports how many buckets are stored.
func (m *InMemory) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.buckets)
}

// SetClock replaces the clock of the limiter and of its fallback.
func (r *Redis) SetClock(now func() time.Time) {
	r.now = now
	r.fallback.now = now
}

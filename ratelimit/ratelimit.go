// Package ratelimit limits how often something may happen per key: requests
// per client, logins per account, mails per user. The limit is a token
// bucket, kept in memory or in Redis.
//
// A bucket holds up to Burst tokens and gains Rate tokens per second. Every
// allowed call takes one token; a call that finds the bucket empty is
// denied and told how long to wait.
//
//	limiter := ratelimit.NewInMemory(ratelimit.Per(100, time.Minute))
//	if ok, retryAfter := limiter.Allow(ctx, userID); !ok { ... }
//
// InMemory counts per process, so with N replicas a key gets N times the
// limit. Redis counts once for all replicas and limits in memory while Redis
// does not answer. httpapi.RateLimit turns a Limiter into a middleware.
package ratelimit

import (
	"context"
	"fmt"
	"time"
)

// Limiter is the port.
type Limiter interface {
	// Allow takes one token from the key's bucket. When the bucket is empty
	// it reports false and the time until the next token.
	Allow(ctx context.Context, key string) (allowed bool, retryAfter time.Duration)
}

// Limit is the size of a token bucket.
type Limit struct {
	// Rate is how many tokens the bucket gains per second.
	Rate float64
	// Burst is how many tokens the bucket holds: that many calls may come at
	// once after a quiet period.
	Burst int
}

// Per is the limit "n calls per period": the bucket holds n tokens and
// refills evenly over the period. Per(100, time.Minute) allows a burst of
// 100 and then one call every 600ms.
func Per(n int, period time.Duration) Limit {
	return Limit{Rate: float64(n) / period.Seconds(), Burst: n}
}

func (l Limit) mustBeValid() {
	if l.Rate <= 0 || l.Burst <= 0 {
		panic(fmt.Sprintf("ratelimit: a limit needs a positive Rate and Burst, got %+v", l))
	}
}

// refillTime is how long an empty bucket needs to fill up. A bucket nobody
// touched for that long is full, which is the same as not stored at all.
func (l Limit) refillTime() time.Duration {
	return time.Duration(float64(l.Burst) / l.Rate * float64(time.Second))
}

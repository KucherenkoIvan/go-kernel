// Package ratelimit limits how often something may happen for each key: requests
// of a client, logins to an account, mails to a user.
//
// The limit is a token bucket. A key's bucket holds up to Burst tokens and gains
// Rate tokens per second. An allowed call takes one; a call that finds none is
// denied and told how long to wait.
//
//	limiter := ratelimit.NewInMemory(ratelimit.Per(100, time.Minute))
//	if ok, retryAfter := limiter.Allow(ctx, userID); !ok { ... }
//
// [InMemory] counts in the process, so with N replicas of a service a key gets N
// times the limit. [Redis] counts once for all replicas, and in memory while
// Redis doesn't answer. Neither returns an error. A limiter doesn't wait or
// queue, and it is no quota: the buckets of InMemory are full again after a
// restart.
//
// Both may be used from several goroutines. Make them with [NewInMemory] and
// [NewRedis], as their zero values don't work. Both panic on a [Limit] that isn't
// positive, the zero one included.
//
// The module is at v0: a minor version may change this API.
package ratelimit

import (
	"context"
	"fmt"
	"math"
	"time"
)

// Limiter is what [InMemory] and [Redis] have in common.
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

// mustBeValid also rejects NaN and an infinite rate, which Per gives for a
// zero period: such a bucket would deny or allow everything.
func (l Limit) mustBeValid() {
	if !(l.Rate > 0) || math.IsInf(l.Rate, 0) || l.Burst <= 0 {
		panic(fmt.Sprintf("ratelimit: a limit needs a positive, finite Rate and a positive Burst, got %+v", l))
	}
}

// maxWait caps every duration the limiter computes: a rate close to zero
// would otherwise overflow time.Duration.
const maxWait = 10 * 365 * 24 * time.Hour

// wait converts seconds to a duration between 1ns and maxWait. It is never
// zero: a denied call always has something to wait for.
func wait(seconds float64) time.Duration {
	if seconds >= maxWait.Seconds() {
		return maxWait
	}
	return max(time.Nanosecond, time.Duration(seconds*float64(time.Second)))
}

// refillTime is how long an empty bucket needs to fill up. A bucket nobody
// touched for that long is full, which is the same as not stored at all.
func (l Limit) refillTime() time.Duration {
	return wait(float64(l.Burst) / l.Rate)
}

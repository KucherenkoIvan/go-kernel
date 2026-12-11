package ratelimit_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/KucherenkoIvan/go-kernel/cache"
	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/internal/testinfra"
	"github.com/KucherenkoIvan/go-kernel/ratelimit"
)

// The same suite runs against both limiters: InMemory always, Redis
// self-provisioned via testcontainers when INTEGRATION=1 (`make
// integration`) or taken from TEST_REDIS_URL when set.
func TestInMemory_Conformance(t *testing.T) {
	conformance(t, func(limit ratelimit.Limit) ratelimit.Limiter { return ratelimit.NewInMemory(limit) })
}

func TestRedis_Conformance(t *testing.T) {
	store := redisStore(t)
	prefix := "gokernel-test:" + ddd.NewEntityID() + ":"
	conformance(t, func(limit ratelimit.Limit) ratelimit.Limiter {
		return ratelimit.NewRedis(store.Client(), limit, ratelimit.WithPrefix(prefix), ratelimit.WithTimeout(5*time.Second))
	})
}

func redisStore(t *testing.T) *cache.Redis {
	t.Helper()
	store, err := cache.NewRedis(context.Background(), testinfra.RedisURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func conformance(t *testing.T, newLimiter func(ratelimit.Limit) ratelimit.Limiter) {
	t.Helper()
	ctx := context.Background()

	t.Run("a burst passes, the next call waits for a token", func(t *testing.T) {
		limiter := newLimiter(ratelimit.Limit{Rate: 5, Burst: 3}) // a token every 200ms
		key := "burst-" + ddd.NewEntityID()
		for i := range 3 {
			if ok, _ := limiter.Allow(ctx, key); !ok {
				t.Fatalf("call %d of the burst was denied", i+1)
			}
		}
		ok, retryAfter := limiter.Allow(ctx, key)
		if ok {
			t.Fatal("the call after the burst was allowed")
		}
		if retryAfter <= 0 || retryAfter > 200*time.Millisecond {
			t.Fatalf("retryAfter = %s, want within one token period (200ms)", retryAfter)
		}

		time.Sleep(retryAfter + 20*time.Millisecond)
		if ok, _ := limiter.Allow(ctx, key); !ok {
			t.Fatal("still denied after waiting retryAfter")
		}
		if ok, _ := limiter.Allow(ctx, key); ok {
			t.Fatal("the wait bought one token, not two")
		}
	})

	t.Run("keys do not share a bucket", func(t *testing.T) {
		limiter := newLimiter(ratelimit.Per(1, time.Hour))
		a, b := "a-"+ddd.NewEntityID(), "b-"+ddd.NewEntityID()
		if ok, _ := limiter.Allow(ctx, a); !ok {
			t.Fatal("first call for a was denied")
		}
		if ok, _ := limiter.Allow(ctx, a); ok {
			t.Fatal("second call for a was allowed")
		}
		if ok, _ := limiter.Allow(ctx, b); !ok {
			t.Fatal("b was denied because of a")
		}
	})

	t.Run("concurrent callers get exactly the burst", func(t *testing.T) {
		limiter := newLimiter(ratelimit.Per(20, time.Hour))
		key := "race-" + ddd.NewEntityID()
		var allowed atomic.Int64
		var wg sync.WaitGroup
		for range 100 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if ok, _ := limiter.Allow(ctx, key); ok {
					allowed.Add(1)
				}
			}()
		}
		wg.Wait()
		if allowed.Load() != 20 {
			t.Fatalf("%d calls allowed, want the burst of 20", allowed.Load())
		}
	})
}

func TestPer(t *testing.T) {
	limit := ratelimit.Per(120, time.Minute)
	if limit.Burst != 120 || limit.Rate != 2 {
		t.Fatalf("Per(120, minute) = %+v, want 2 tokens per second and a burst of 120", limit)
	}
}

// A limit that would deny or allow everything is a wiring mistake, such as
// Per(100, cfg.Window) with the window unset.
func TestNew_PanicsOnALimitThatCannotWork(t *testing.T) {
	for name, limit := range map[string]ratelimit.Limit{
		"zero":            {},
		"zero period":     ratelimit.Per(100, 0),
		"negative rate":   {Rate: -1, Burst: 1},
		"no burst":        {Rate: 1},
		"not a number":    {Rate: math.NaN(), Burst: 1},
		"negative period": ratelimit.Per(100, -time.Second),
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("NewInMemory accepted %+v", limit)
				}
			}()
			ratelimit.NewInMemory(limit)
		})
	}
}

func TestInMemory_ExtremeLimitsStayFinite(t *testing.T) {
	ctx := context.Background()

	// a rate close to zero: the durations saturate instead of overflowing
	slow := ratelimit.NewInMemory(ratelimit.Limit{Rate: 1e-10, Burst: 1})
	if ok, _ := slow.Allow(ctx, "k"); !ok {
		t.Fatal("first call denied")
	}
	for range 3 {
		ok, retryAfter := slow.Allow(ctx, "k")
		if ok || retryAfter <= 0 {
			t.Fatalf("ok=%v retryAfter=%s, want denied with a positive wait", ok, retryAfter)
		}
	}

	// a denied call never comes with a zero wait, however little is missing
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	fast := ratelimit.NewInMemory(ratelimit.Limit{Rate: 3, Burst: 1})
	fast.SetClock(func() time.Time { return now })
	fast.Allow(ctx, "k")
	for range 1000 {
		now = now.Add(333333333 * time.Nanosecond) // a hair under one token
		if ok, retryAfter := fast.Allow(ctx, "k"); !ok && retryAfter <= 0 {
			t.Fatalf("denied with retryAfter = %s", retryAfter)
		}
	}
}

func TestInMemory_RefillsOverTimeAndForgetsIdleKeys(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	limiter := ratelimit.NewInMemory(ratelimit.Per(10, 10*time.Second)) // 1 token per second
	limiter.SetClock(func() time.Time { return now })
	ctx := context.Background()

	for range 10 {
		limiter.Allow(ctx, "k")
	}
	ok, retryAfter := limiter.Allow(ctx, "k")
	if ok || retryAfter != time.Second {
		t.Fatalf("empty bucket: ok=%v retryAfter=%s, want denied for 1s", ok, retryAfter)
	}

	now = now.Add(3500 * time.Millisecond) // 3.5 tokens
	for i := range 3 {
		if ok, _ := limiter.Allow(ctx, "k"); !ok {
			t.Fatalf("call %d after 3.5s was denied", i+1)
		}
	}
	if ok, retryAfter := limiter.Allow(ctx, "k"); ok || retryAfter != 500*time.Millisecond {
		t.Fatalf("half a token left: ok=%v retryAfter=%s, want denied for 500ms", ok, retryAfter)
	}

	// a bucket never grows past the burst
	now = now.Add(time.Hour)
	allowed := 0
	for range 50 {
		if ok, _ := limiter.Allow(ctx, "k"); ok {
			allowed++
		}
	}
	if allowed != 10 {
		t.Fatalf("after an idle hour %d calls passed, want the burst of 10", allowed)
	}

	// keys that went quiet are dropped, so the map does not grow forever
	for i := range 1000 {
		limiter.Allow(ctx, "visitor-"+string(rune('a'+i%26))+ddd.NewEntityID())
	}
	now = now.Add(time.Minute)
	limiter.Allow(ctx, "k")
	if n := limiter.Len(); n != 1 {
		t.Fatalf("%d buckets stored after the idle keys refilled, want 1", n)
	}
}

func TestRedis_ReplicasShareOneBucket(t *testing.T) {
	store := redisStore(t)
	prefix := "gokernel-test:" + ddd.NewEntityID() + ":"
	limit := ratelimit.Per(4, time.Hour)
	first := ratelimit.NewRedis(store.Client(), limit, ratelimit.WithPrefix(prefix), ratelimit.WithTimeout(5*time.Second))
	second := ratelimit.NewRedis(store.Client(), limit, ratelimit.WithPrefix(prefix), ratelimit.WithTimeout(5*time.Second))
	ctx := context.Background()

	allowed := 0
	for range 4 {
		for _, replica := range []*ratelimit.Redis{first, second} {
			if ok, _ := replica.Allow(ctx, "user-1"); ok {
				allowed++
			}
		}
	}
	if allowed != 4 {
		t.Fatalf("two replicas allowed %d calls together, want the limit of 4", allowed)
	}

	// the bucket expires once it would be full again
	ttl, err := store.Client().PTTL(ctx, prefix+"user-1").Result()
	if err != nil || ttl <= 0 || ttl > time.Hour+time.Second {
		t.Fatalf("bucket ttl = %s err=%v, want about the refill time", ttl, err)
	}
}

// brokenRedis fails every script call and counts them.
type brokenRedis struct {
	redis.Scripter
	calls atomic.Int64
	fixed atomic.Pointer[redis.Client]
}

func (b *brokenRedis) EvalSha(ctx context.Context, sha string, keys []string, args ...any) *redis.Cmd {
	if client := b.fixed.Load(); client != nil {
		return client.EvalSha(ctx, sha, keys, args...)
	}
	b.calls.Add(1)
	cmd := redis.NewCmd(ctx)
	cmd.SetErr(errors.New("dial tcp: connection refused"))
	return cmd
}

func (b *brokenRedis) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	if client := b.fixed.Load(); client != nil {
		return client.Eval(ctx, script, keys, args...)
	}
	return b.EvalSha(ctx, "", keys, args...)
}

func TestRedis_LimitsInMemoryWhileRedisIsDown(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	var logs bytes.Buffer
	broken := &brokenRedis{}
	limiter := ratelimit.NewRedis(broken, ratelimit.Per(3, time.Hour),
		ratelimit.WithCooldown(5*time.Second),
		ratelimit.WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
	limiter.SetClock(func() time.Time { return now })
	ctx := context.Background()

	allowed := 0
	for range 10 {
		if ok, _ := limiter.Allow(ctx, "user-1"); ok {
			allowed++
		}
	}
	if allowed != 3 {
		t.Fatalf("%d calls allowed during the outage, want the limit of 3: neither all nor none", allowed)
	}
	if calls := broken.calls.Load(); calls != 1 {
		t.Fatalf("redis was called %d times in the cooldown, want 1", calls)
	}

	// after the cooldown Redis is tried again, once
	now = now.Add(6 * time.Second)
	limiter.Allow(ctx, "user-1")
	limiter.Allow(ctx, "user-1")
	if calls := broken.calls.Load(); calls != 2 {
		t.Fatalf("redis was called %d times after the cooldown, want 2", calls)
	}
	if n := strings.Count(logs.String(), "limiting in memory"); n != 1 {
		t.Fatalf("the outage was logged %d times, want once:\n%s", n, logs.String())
	}
}

func TestRedis_ComesBackAfterAnOutage(t *testing.T) {
	store := redisStore(t)
	now := time.Now()
	var logs bytes.Buffer
	broken := &brokenRedis{}
	limiter := ratelimit.NewRedis(broken, ratelimit.Per(2, time.Hour),
		ratelimit.WithPrefix("gokernel-test:"+ddd.NewEntityID()+":"),
		ratelimit.WithTimeout(5*time.Second),
		ratelimit.WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
	limiter.SetClock(func() time.Time { return now })
	ctx := context.Background()

	limiter.Allow(ctx, "user-1") // fails, falls back
	broken.fixed.Store(store.Client())
	now = now.Add(time.Minute)

	// the count continues in Redis with a full bucket: the limit of 2 again
	allowed := 0
	for range 5 {
		if ok, _ := limiter.Allow(ctx, "user-1"); ok {
			allowed++
		}
	}
	if allowed != 2 {
		t.Fatalf("%d calls allowed after Redis came back, want 2", allowed)
	}
	if !strings.Contains(logs.String(), "redis is back") {
		t.Fatalf("the recovery was not logged:\n%s", logs.String())
	}
}

// A caller that gave up is not a Redis failure: the next caller still goes
// to Redis.
func TestRedis_CancelledCallerDoesNotOpenTheCooldown(t *testing.T) {
	broken := &brokenRedis{}
	limiter := ratelimit.NewRedis(broken, ratelimit.Per(3, time.Hour))

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	limiter.Allow(cancelled, "user-1")
	limiter.Allow(context.Background(), "user-1")
	if calls := broken.calls.Load(); calls != 2 {
		t.Fatalf("redis was called %d times, want 2: the cancelled call must not start the cooldown", calls)
	}
}

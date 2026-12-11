package ratelimit

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis keeps the buckets in Redis, so all replicas of a service count
// against one limit. One Allow is one script call: the read, the refill and
// the take happen atomically on the server, by the server's clock. The
// script reads the clock before it writes, which needs Redis 5 or later.
//
// While Redis does not answer, Allow limits in memory instead, per process:
// a Redis outage neither opens the gate nor closes it. After a failed call
// Redis is left alone for the cooldown, so requests do not each wait for a
// timeout.
type Redis struct {
	client   redis.Scripter
	limit    Limit
	prefix   string
	timeout  time.Duration
	cooldown time.Duration
	logger   *slog.Logger
	fallback *InMemory
	now      func() time.Time

	mu        sync.Mutex
	openUntil time.Time // Redis is skipped until then
	failing   bool
}

var _ Limiter = (*Redis)(nil)

// RedisOption customizes NewRedis.
type RedisOption func(*Redis)

// WithPrefix sets the key prefix in Redis. Default "ratelimit:". Two
// limiters with different limits need different prefixes, or they would
// share buckets.
func WithPrefix(prefix string) RedisOption {
	return func(r *Redis) { r.prefix = prefix }
}

// WithTimeout bounds one call to Redis. Default 200ms: the call sits on the
// request path.
func WithTimeout(d time.Duration) RedisOption {
	return func(r *Redis) { r.timeout = d }
}

// WithCooldown sets how long Redis is skipped after a failed call. Default 5s.
func WithCooldown(d time.Duration) RedisOption {
	return func(r *Redis) { r.cooldown = d }
}

// WithLogger sets the logger for the two lines "Redis failed, limiting in
// memory" and "Redis is back". Defaults to slog.Default().
func WithLogger(logger *slog.Logger) RedisOption {
	return func(r *Redis) { r.logger = logger }
}

// NewRedis creates a limiter on a go-redis client; cache.Redis.Client()
// returns one. It panics on a limit without a positive Rate and Burst.
//
//	store, _ := cache.NewRedis(ctx, cfg.RedisURL)
//	limiter := ratelimit.NewRedis(store.Client(), ratelimit.Per(100, time.Minute))
func NewRedis(client redis.Scripter, limit Limit, opts ...RedisOption) *Redis {
	limit.mustBeValid()
	r := &Redis{
		client:   client,
		limit:    limit,
		prefix:   "ratelimit:",
		timeout:  200 * time.Millisecond,
		cooldown: 5 * time.Second,
		logger:   slog.Default(),
		fallback: NewInMemory(limit),
		now:      time.Now,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// takeToken is the whole decision in one atomic call. The bucket is a hash
// of the token count and the time it was computed at; it expires once it
// would be full again (ARGV[3], milliseconds, which also caps the wait).
// Fractions are stored with all their digits: a rounded count would lose
// the small refills of a slow rate under frequent calls.
var takeToken = redis.NewScript(`
local rate = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local time = redis.call('TIME')
local now = tonumber(time[1]) + tonumber(time[2]) / 1000000

local state = redis.call('HMGET', KEYS[1], 'tokens', 'at')
local tokens = tonumber(state[1])
local at = tonumber(state[2])
if tokens == nil or at == nil then
  tokens = burst
  at = now
end
tokens = math.min(burst, tokens + math.max(0, now - at) * rate)

local allowed = 0
local retry_ms = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
else
  retry_ms = math.max(1, math.min(tonumber(ARGV[3]), math.ceil((1 - tokens) / rate * 1000)))
end

redis.call('HSET', KEYS[1], 'tokens', string.format('%.17g', tokens), 'at', string.format('%.17g', now))
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return {allowed, retry_ms}
`)

func (r *Redis) Allow(ctx context.Context, key string) (bool, time.Duration) {
	if r.skipped() {
		return r.fallback.Allow(ctx, key)
	}

	callCtx, cancel := context.WithTimeout(ctx, r.timeout)
	ttl := (r.limit.refillTime() + time.Second).Milliseconds()
	result, err := takeToken.Run(callCtx, r.client, []string{r.prefix + key}, r.limit.Rate, r.limit.Burst, ttl).Int64Slice()
	cancel()
	if err != nil || len(result) != 2 {
		if ctx.Err() == nil { // a caller that went away says nothing about Redis
			r.failed(err)
		}
		return r.fallback.Allow(ctx, key)
	}
	r.answered()
	return result[0] == 1, time.Duration(result[1]) * time.Millisecond
}

func (r *Redis) skipped() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now().Before(r.openUntil)
}

func (r *Redis) failed(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.openUntil = r.now().Add(r.cooldown)
	if !r.failing {
		r.failing = true
		r.logger.Warn("ratelimit: redis failed, limiting in memory", "error", err)
	}
}

func (r *Redis) answered() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failing {
		r.failing = false
		r.logger.Info("ratelimit: redis is back")
	}
}

# ratelimit

Limits how often something may happen per key (requests per client, logins per account) with a token bucket: a bucket holds up to `Burst` tokens, gains `Rate` tokens per second, and every allowed call takes one.

- `Limiter` — the port: `Allow(ctx, key) (allowed, retryAfter)`
- `Limit{Rate, Burst}` / `Per(n, period)` — the bucket size; `Per(100, time.Minute)` is a burst of 100, then one call every 600ms
- `InMemory` — buckets in the process: single-binary deployments and tests; with N replicas a key gets N times the limit
- `Redis` — buckets in Redis, one limit for all replicas, one atomic script call per `Allow`; limits in memory while Redis does not answer and leaves Redis alone for a cooldown
- [`httpapi.RateLimit`](../httpapi/) — the Gin middleware: 429 `rate_limited` + `Retry-After`, with a shadow mode that only logs

```go
store, _ := cache.NewRedis(ctx, cfg.RedisURL)
limiter := ratelimit.NewRedis(store.Client(), ratelimit.Per(100, time.Minute))

api := r.Group("/api", httpapi.RateLimit(limiter, httpapi.ClientIP))
```

Both limiters pass the same conformance suite; the Redis run self-provisions via testcontainers (`make integration`), or uses `TEST_REDIS_URL` when set.

Guide: [docs/guides/ratelimit.md](../docs/guides/ratelimit.md)

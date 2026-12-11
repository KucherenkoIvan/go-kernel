# Rate limiting

Limits how often something may happen per key: requests per client, login attempts per account, mails per user. Package readme: [`ratelimit/README.md`](../../ratelimit/README.md).

## The token bucket

Every key has a bucket. It holds up to `Burst` tokens and gains `Rate` tokens per second. An allowed call takes one token. A call that finds the bucket empty is denied and told how long until the next token.

```go
ratelimit.Limit{Rate: 2, Burst: 10} // 10 calls at once after a quiet period, then 2 per second
ratelimit.Per(100, time.Minute)     // the same thing spelled as "100 per minute": Burst 100, Rate 100/60
```

`Burst` is how much a client may send at once. `Rate` is what it may sustain. A client that stays under the rate never notices the limit.

## Two limiters

| | `ratelimit.InMemory` | `ratelimit.Redis` |
|---|---|---|
| Where the buckets live | In the process | In Redis |
| With N replicas | A key gets N times the limit | One limit for all replicas |
| Cost of `Allow` | A map access under a mutex | One script call, bounded at 200ms (`WithTimeout`) |
| Clock | The process clock | The Redis server clock, so replicas with different clocks agree |
| Use it for | Single-binary deployments, tests, limits that protect this process | Limits that are a promise to the client |

```go
// one process
limiter := ratelimit.NewInMemory(ratelimit.Per(100, time.Minute))

// several replicas
store, err := cache.NewRedis(ctx, cfg.RedisURL)
limiter := ratelimit.NewRedis(store.Client(), ratelimit.Per(100, time.Minute))
```

Both satisfy `ratelimit.Limiter`, so the choice is a composition-root concern. The Redis limiter needs Redis 5 or later. Idle buckets clean themselves up: the in-memory limiter drops a bucket once it has refilled, and a Redis bucket expires at the same point.

Two limiters with different limits on one Redis need different key prefixes, or they share buckets: `ratelimit.WithPrefix("login:")`.

## When Redis is down

`ratelimit.Redis` does not return errors. While Redis does not answer, it limits in memory, per process, with the same limit:

- The gate neither opens (an outage is when a limit matters most) nor closes (the service keeps working).
- After a failed call Redis is skipped for a cooldown, 5s by default (`WithCooldown`), so requests do not each wait for the timeout. The first call after the cooldown tries Redis again.
- The outage is logged once, and the recovery once (`WithLogger`).

During the outage every replica counts on its own, starting from full buckets, so a key can get up to N times the limit until Redis is back.

## HTTP middleware

```go
api := r.Group("/api", httpapi.RateLimit(limiter, httpapi.ClientIP))
```

A request over the limit gets the standard error body with status 429 and the wait in seconds:

```
HTTP/1.1 429 Too Many Requests
Retry-After: 3

{"error":{"code":"rate_limited","requestId":"0190..."}}
```

The second argument names the bucket a request counts against. A request with an empty key is not limited.

| Key | Use |
|---|---|
| `httpapi.ClientIP` | Anonymous traffic. Behind a proxy, name the proxy with `r.SetTrustedProxies` first, or every request has the proxy's address and shares one bucket |
| The authenticated principal | Logged-in traffic. Mount the auth middleware before the limiter |
| A request field, such as the account in a login form | Attempts against one target, whoever sends them |

```go
byPrincipal := func(c *gin.Context) string {
	p, ok := auth.PrincipalFrom(c.Request.Context())
	if !ok {
		return ""
	}
	return p.UserID
}
```

### Shadow mode

A limit that is too tight cuts off real users. Run a new limit in shadow mode first: the middleware lets every request through and logs the ones it would have rejected, with the key and the route.

```go
httpapi.RateLimit(limiter, httpapi.ClientIP, httpapi.RateLimitShadow(logger))
```

Read the log for a few days, adjust the limit, then remove the option.

## Outside HTTP

`Allow` is a plain call, so anything can be limited: a use-case that sends mail, a consumer that calls a paid API.

```go
if ok, retryAfter := limiter.Allow(ctx, "mail:"+string(userID)); !ok {
	return &TooManyMailsError{RetryAfter: retryAfter}
}
```

The limiter is infrastructure. A use-case reaches it through a port of its own, as it reaches any other adapter.

## Testing

`ratelimit.NewInMemory` is the test fake: real behavior, no container. A test that must not be limited gets a generous limit, not a mock.

## Anti-patterns

| Anti-pattern | Why it is bad | The right way |
|-------------|-------------|---------------|
| `InMemory` behind a load balancer for a limit promised to clients | Every replica counts on its own | `ratelimit.Redis` |
| `httpapi.ClientIP` behind a proxy without `SetTrustedProxies` | All clients share the proxy's bucket | Name the proxy, or key by principal |
| Trusting every proxy to make `ClientIP` "work" | A client sets `X-Forwarded-For` and gets a fresh bucket per request | Trust only your own proxies |
| One limiter instance for two different limits on Redis | Both limits take tokens from the same buckets | One limiter per limit, each with its own `WithPrefix` |
| Turning a new limit on in production at once | The first sign of a wrong number is users cut off | `RateLimitShadow` first |
| Failing open on a Redis error by hand | The limit disappears exactly during incidents | `ratelimit.Redis` already falls back to memory |
| The key built from unbounded user input, such as a raw header or a submitted username | Each new value is a new bucket: no limit, and the in-memory limiter keeps every bucket until it refills, with nothing bounding their number | Keys from identity or address; for attempts against a target, limit by address first |

# httpapi

JSON REST APIs on Gin with the same guarantees as `grpckit`, HTTP edition. The containment rule: `gin.Context` never leaves a feature's `adapters/httpapi/`.

- `NewRouter` — a plain `*gin.Engine` with the standard chain installed: request-id → recovery → error mapping (behind `Compress` with `WithCompression()`); plain Gin from there on (groups, ecosystem middleware)
- `Fail(c, err)` — the single failure path; the middleware maps `*HTTPError` → its status, domain errors → 400 or the `WithErrorStatus` mapping, everything else → masked 500
- Uniform error body: `{"error":{"code":"coupon_exhausted","requestId":"..."}}`; a domain error with an `ErrorDetails()` method adds `"details":{...}` next to the code
- `BadRequest` / `Unauthorized` / `Forbidden` / `NotFound` / `NewError` — transport-level errors
- `Run` / `Serve` — serve on a TCP address or a caller's listener until ctx cancel, then graceful shutdown bounded at 10s; header and idle timeouts set
- `RateLimit(limiter, key)` — per-key limits from [`ratelimit`](../ratelimit/): 429 `rate_limited` + `Retry-After`; `RateLimitShadow` logs instead of rejecting; `ClientIP` as the key for anonymous traffic
- `SameOrigin()` — refuses state-changing requests a browser sent from another origin (403 `cross_origin_request`, no token or session needed); `AllowedHosts(hosts...)` — refuses any request with a foreign `Host` (403 `host_not_allowed`, the defence against DNS rebinding); `WithSameOrigin()` and `WithAllowedHosts(hosts...)` put them on every route of the router; `LoopbackHosts(port)` and `CheckLoopbackListen(addr)` for a local tool without a login
- `Compress()` / `WithCompression()` — gzips text answers of `CompressMinSize` (1 KiB) or more for a client that accepts gzip; `Vary: Accept-Encoding` merged into one line, a gzipped answer's ETag made weak so it still revalidates, already encoded answers (such as `webui` assets), range requests and event streams pass through; `AcceptsEncoding` and `AddVary` are its helpers
- Unknown routes answer `404 not_found` in the same body; no proxy is trusted for `c.ClientIP()` until `r.SetTrustedProxies` names one

```go
r := httpapi.NewRouter(httpapi.WithErrorStatus("coupon_not_found", http.StatusNotFound))
couponHandlers.RegisterRoutes(r.Group("/api"))
err := httpapi.Run(ctx, r, cfg.HTTPAddr)
```

A `grpckit.RemoteDomainError` from a downstream call maps to a clean 4xx automatically — domain errors flow service→service→client with zero re-mapping code.

Guides: [docs/guides/http.md](../docs/guides/http.md), [docs/guides/middleware-auth.md](../docs/guides/middleware-auth.md)

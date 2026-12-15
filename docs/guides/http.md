# HTTP (REST API)

JSON REST APIs on [Gin](https://github.com/gin-gonic/gin). The kernel side lives in [`httpapi`](../../httpapi/README.md) — the HTTP mirror of `grpckit`: same request-id, same two-outcome error contract, same graceful lifecycle.

## Where HTTP sits in the architecture

The HTTP handler set is an adapter (`features/<feature>/adapters/httpapi/`) at the same altitude as the gRPC controller — a thin transport layer that binds input, calls use-cases, and returns results. A feature may expose both transports side by side:

```
features/coupon/adapters/
  grpc/coupon_controller.go
  httpapi/coupon_handlers.go
```

**The containment rule:** `gin.Context` never leaves `adapters/httpapi/`. Use-cases take `context.Context` and typed arguments. Everything Gin-specific — binding, routing, middleware — stays in the adapter, which is what keeps the router swappable and the application layer transport-agnostic.

## Quick start

```go
// cmd/<app>/main.go
r := httpapi.NewRouter(
	httpapi.WithLogger(logger),
	httpapi.WithErrorStatus("coupon_not_found", http.StatusNotFound),
)
couponHandlers.RegisterRoutes(r.Group("/api"))

err := httpapi.Run(ctx, r, cfg.HTTPAddr) // serves until ctx cancel, then graceful shutdown
```

`NewRouter` returns a plain `*gin.Engine` with the standard middleware chain installed (request-id → recovery → error mapping, behind `Compress` when the router has `WithCompression()`). From there on it is ordinary Gin — groups, custom middleware, the whole ecosystem.

Two defaults differ from a bare `gin.New()`:

- Unknown routes answer `404` with `{"error":{"code":"not_found",...}}`. Call `r.NoRoute(...)` to replace it, for example with an HTML page.
- No proxy is trusted, so `c.ClientIP()` returns the address of the direct peer and ignores `X-Forwarded-For`. Behind a load balancer, name it with `r.SetTrustedProxies([]string{"10.0.0.0/8"})`.

## Serving

`httpapi.Run(ctx, r, addr)` listens on a TCP address. `httpapi.Serve(ctx, r, lis)` takes a listener the caller opened: a Unix socket, an inherited fd, or a port the OS picked in a test. Both serve until `ctx` is cancelled and then give in-flight requests 10 seconds to finish. Requests still running after that have their connections closed, which cancels their request contexts, and the call returns an error. Handlers must return when their request context is cancelled.

The server limits request headers to 10 seconds and idle keep-alive connections to 2 minutes. It sets no limit on the body or the handler, since uploads and streaming responses need their own. Put those on the route, with `http.MaxBytesReader` and a context deadline.

`httpapi.WithCompression()` gzips every text answer of `CompressMinSize` (1 KiB) or more (HTML, JSON and `+json` types, CSS, JavaScript, SVG, XML, plain text) for a client that accepts gzip. It runs first in the chain, so error answers and the unknown-route 404 are covered too. Answers that already carry a `Content-Encoding` pass through, which is how `webui` assets keep their stored brotli and gzip forms, and so do range requests, event streams, answers without a body and answers under 1 KiB. A gzipped answer's `ETag` becomes weak (`W/"…"`): `If-None-Match` compares weakly, so a handler that answers conditional requests still answers 304. Every answer gets `Vary: Accept-Encoding`, merged into the answer's one `Vary` line. Streaming answers flush through it, gzipped as they go.

The middleware holds the first 1 KiB back to decide, and `c.Writer.Written()` is true from the first write as usual, so code that checks whether a handler answered keeps working. `httpapi.AcceptsEncoding(header, coding)` and `httpapi.AddVary(h, names...)` are the two helpers it uses, exported for handlers that negotiate or vary on their own.

Each feature exposes its routes from the adapter; the composition root mounts them:

```go
// features/coupon/adapters/httpapi/coupon_handlers.go
func (h *CouponHandlers) RegisterRoutes(r gin.IRouter) {
	r.GET("/coupons/:id", h.GetCoupon)
	r.POST("/coupons/:id/use", h.UseCoupon)
}
```

## Handlers

A handler does three things: bind/validate, call the use-case, respond. Failures go through `httpapi.Fail` — never hand-written error JSON:

```go
type useCouponRequest struct {
	UserID string `json:"userId" binding:"required,uuid"`
}

func (h *CouponHandlers) UseCoupon(c *gin.Context) {
	var req useCouponRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, httpapi.BadRequest("invalid_request", err))
		return
	}

	err := h.useCoupon.Execute(c.Request.Context(),
		domain.UserID(req.UserID), domain.CouponID(c.Param("id")))
	if err != nil {
		httpapi.Fail(c, err) // domain errors map themselves — see below
		return
	}
	c.Status(http.StatusNoContent)
}
```

DTOs live in the adapter and are validated at bind time with `binding` tags ([validator/v10](https://github.com/go-playground/validator) — the analog of input-DTO validation at the transport). Convert to domain types immediately after binding.

## Error contract

Every error response has one shape:

```json
{"error": {"code": "coupon_exhausted", "requestId": "0190..."}}
```

`httpapi.Fail(c, err)` records the error; the middleware maps it by precedence:

| Error | Response |
|---|---|
| `*httpapi.HTTPError` (`BadRequest`, `Unauthorized`, `Forbidden`, `NotFound`, `NewError`) | its status + code |
| ddd domain error (`ddd.IsDomainError`), also wrapped | 400 (or the `WithErrorStatus` mapping) + the domain code, without the wrapping text, + its details if it has any |
| anything else, or a panic | 500 `"internal_error"` — the error is logged server-side, never sent |

Two properties worth knowing:

- **Domain errors from downstream gRPC calls map automatically.** `grpckit.RemoteDomainError` embeds `ddd.DomainError`, so a use-case that propagates a domain error received from another service still produces a clean 4xx with the original code — no re-mapping code anywhere.
- **Internals never leak.** Infrastructure errors and panics reach clients only as `"internal_error"`; the real error goes to the log with the request id.

A domain error with an `ErrorDetails()` method (see [ddd](./ddd.md#domain-errors)) adds a `details` object of string values:

```json
{"error": {"code": "quota_exceeded", "details": {"limit": "10"}, "requestId": "0190..."}}
```

The key is absent for an error without details and for every error that is not a domain error. Details are sent as the error returned them, so they hold only what the client may see. A domain error received from a downstream gRPC call answers with its code alone: its details were written for this service and stop here.

HTTP sets no size limit, gRPC does (past about 4 KiB the status goes out without details). Keep details to a few short facts and both transports carry them.

## Request id

Every request runs with an id in `c.Request.Context()` — taken from the `x-request-id` header or generated — and the response echoes it in the same header. It is shared with `grpckit` through the [`requestid`](../../requestid/README.md) package, so the id survives HTTP → use-case → gRPC hops and appears in every log line and error body along the way.

## Custom middleware & auth

Standard Gin composition — see the [middleware & auth guide](./middleware-auth.md) for the full pattern across both transports.

## Rate limiting

`httpapi.RateLimit(limiter, key)` rejects the requests over a per-key limit with 429 `rate_limited` and a `Retry-After` header; `httpapi.RateLimitShadow(logger)` logs them instead. The limiter comes from [`ratelimit`](./ratelimit.md), in memory or in Redis:

```go
limiter := ratelimit.NewInMemory(ratelimit.Per(100, time.Minute))
api := r.Group("/api", httpapi.RateLimit(limiter, httpapi.ClientIP))
```

## Requests from a browser

A browser sends a service whatever any open page tells it to. Two middlewares refuse the requests the service's own pages didn't make. Neither needs a session or a token, so they also cover a service without a login, where there is no cookie for `SameSite` to protect.

`httpapi.SameOrigin()` refuses a state-changing request (any method but GET, HEAD and OPTIONS) that a browser sent from another origin: 403 `cross_origin_request`. This is the defence against cross-site request forgery. The check is `net/http`'s `CrossOriginProtection`: the browser's `Sec-Fetch-Site` header, or for a browser without it `Origin` compared with `Host`. A request with neither header passes: it comes from curl, from another service, or from a browser too old to send them, and every current browser sends `Sec-Fetch-Site` on a cross-site request. Safe methods always pass, so a GET handler must not change state.

`httpapi.AllowedHosts(hosts...)` refuses any request whose `Host` header is not on the list: 403 `host_not_allowed`. This is the defence against DNS rebinding. A page on another site points its own name at `127.0.0.1` or a private address, and the browser then treats the service as that page's origin, free to read and to write. `SameOrigin` can't see it, because to the browser the request is same-origin. The request still carries the attacker's name in `Host`. Each host is written the way a browser sends it, `tool.example.net` or `localhost:8080`, and the check covers every method, since a rebinding page must not read either.

A local tool without a login needs both, on every route, and a listen address that is loopback only:

```go
if err := httpapi.CheckLoopbackListen(cfg.HTTPAddr); err != nil { // refuses 0.0.0.0, :: and an empty host
	return err
}
_, port, _ := net.SplitHostPort(cfg.HTTPAddr)

r := httpapi.NewRouter(
	httpapi.WithAllowedHosts(httpapi.LoopbackHosts(port)...),
	httpapi.WithSameOrigin(),
)
```

The router options put both in the standard chain, so they cover every route, the unknown ones included. `AllowedHosts` belongs on the whole router: on some routes only, a rebinding page reads the rest. `SameOrigin` is also useful as plain middleware on a group of cookie-authenticated routes, when the same router serves an API to other origins. Don't install either with a late `r.Use`: gin gives a middleware only to the routes and groups registered after the call, and the earlier ones stay open without any sign of it.

`LoopbackHosts(port)` is `localhost`, `127.0.0.1` and `[::1]` with the port. It panics on an empty port and on `0`: when the tool listens on port 0, pass the port the listener got, not the configured one. A tool reached under another name or another `127.0.0.0/8` address adds that host to the list.

`SameOrigin` passes every GET, and browsers let any page open a WebSocket to any origin. A WebSocket endpoint has to check `Origin` itself.

A service behind a login still wants `SameOrigin` on its cookie-authenticated routes. A JSON API called by other origins on purpose (a separate frontend, with CORS and a bearer token) is the one case that leaves it off.

## Server-rendered HTML

For an HTML UI on the same router (Go templates + htmx, error *pages* coexisting with the JSON contract), see the [web UI guide](./webui.md).

## Testing

Plain `httptest`, no network — see [`httpapi/httpapi_test.go`](../../httpapi/httpapi_test.go) for the full pattern:

```go
r := httpapi.NewRouter(httpapi.WithLogger(discard))
handlers.RegisterRoutes(r.Group("/api"))

req := httptest.NewRequest("POST", "/api/coupons/c-1/use", body)
w := httptest.NewRecorder()
r.ServeHTTP(w, req)
```

## Anti-patterns

| Anti-pattern | The right way |
|-------------|---------------|
| `gin.Context` in application or domain code | Handlers extract typed values; use-cases take `context.Context` |
| A second response shape for errors that carry data | `ErrorDetails()` on the domain error; the body gets `details` next to `code` |
| Hand-written error JSON in handlers | `httpapi.Fail(c, err)` + the uniform contract |
| Mapping domain errors to statuses in handlers | Return the domain error; configure `WithErrorStatus` once |
| Business logic in handlers | Handlers bind, call a use-case, respond |
| Reading `gin.Context` keys for identity | Principal lives in `c.Request.Context()` via the `auth` package |
| Raw `binding`-less DTO fields | Every input field carries a `binding` tag |
| A local tool without a login and without `WithAllowedHosts` + `WithSameOrigin` | Any page open in the browser can submit its forms, and a rebinding page can read it; give both options to `NewRouter` |
| `r.Use(httpapi.Compress())`, or a third-party gzip middleware | `httpapi.WithCompression()`: first in the chain, so it covers every route and every error answer, and it leaves `webui`'s stored encodings alone |
| `r.Use(httpapi.SameOrigin())` after routes are registered | The earlier routes don't get it; use the `NewRouter` options |
| A local tool listening on `0.0.0.0` or `:8080` | `CheckLoopbackListen` at startup |
| A GET handler that changes state | `SameOrigin` passes safe methods; change state only on POST, PUT, PATCH and DELETE |
| Using `c.ClientIP()` for rate limits or audit behind a proxy without `SetTrustedProxies` | Name the proxies; until then `ClientIP()` is the proxy's address, which is safe but not the client's |

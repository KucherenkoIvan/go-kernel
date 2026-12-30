// Package httpapi makes JSON APIs on the web framework Gin that treat errors,
// panics and request ids in one way.
//
// A handler reports a failure with [Fail], and the router from [NewRouter]
// writes the answer, always in the form of [ErrorResponse]:
//
//   - an [HTTPError], such as [BadRequest] makes, has its own status and code;
//   - a domain error, an expected business error made with package ddd, gives
//     400, or the status set by [WithErrorStatus], and the error's code;
//   - any other error, and a panic, is logged, and the client gets 500 with the
//     code "internal_error" and nothing of the cause.
//
// Every request has a request id in its context, from the header "x-request-id"
// or a new one. The answer carries it too, so a user's report leads to the log.
//
// The router is a plain [gin.Engine], so other Gin middleware works with it. The
// package also has a server with a graceful shutdown ([Run]), a rate limit
// ([RateLimit]), compression ([Compress]) and the checks that a service needs
// which a browser reaches ([SameOrigin], [AllowedHosts]). It has no login.
//
// Keep [gin.Context] in the handlers: they read the request, call the business
// code with plain values and the request's [context.Context], and write the
// answer.
//
// Set routes and middleware before the server starts; after that the router
// serves many requests at once. The middleware may be shared by several routers.
// [Run] and [Serve] return wrapped errors, and nil after a clean shutdown.
//
// The module is at v0: a minor version may change this API.
package httpapi

import (
	"log/slog"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
)

type routerConfig struct {
	logger        *slog.Logger
	errorStatuses map[string]int
	checkHosts    bool
	allowedHosts  []string
	sameOrigin    bool
	compress      bool
}

// RouterOption customizes NewRouter.
type RouterOption func(*routerConfig)

// WithLogger sets the logger for handler errors and panics.
// Defaults to slog.Default().
func WithLogger(logger *slog.Logger) RouterOption {
	return func(c *routerConfig) { c.logger = logger }
}

// WithErrorStatus maps a domain error code to an HTTP status, e.g.
//
//	httpapi.WithErrorStatus("coupon_not_found", http.StatusNotFound)
//
// Unmapped domain errors default to 400.
func WithErrorStatus(domainCode string, status int) RouterOption {
	return func(c *routerConfig) { c.errorStatuses[domainCode] = status }
}

// WithAllowedHosts installs AllowedHosts in the standard chain, so it
// covers every route of the router, the unknown ones included. NewRouter
// panics without hosts, as AllowedHosts does.
func WithAllowedHosts(hosts ...string) RouterOption {
	return func(c *routerConfig) { c.checkHosts, c.allowedHosts = true, hosts }
}

// WithSameOrigin installs SameOrigin in the standard chain, so it covers
// every route of the router.
func WithSameOrigin() RouterOption {
	return func(c *routerConfig) { c.sameOrigin = true }
}

// WithCompression installs Compress in the standard chain, so every
// answer of the router that is text of 1 KiB or more goes out gzipped to
// a client that accepts it.
func WithCompression() RouterOption {
	return func(c *routerConfig) { c.compress = true }
}

// NewRouter creates a *gin.Engine with the standard middleware chain
// installed. Mount feature routes on it (plain gin from here on — groups,
// custom middleware, the whole ecosystem), then start it with Run. Unknown
// routes answer 404 "not_found" in the error contract, and no proxy is
// trusted for c.ClientIP() until r.SetTrustedProxies names one. Without the
// variable GIN_MODE it puts Gin into release mode, for the whole process:
//
//	r := httpapi.NewRouter(httpapi.WithLogger(logger))
//	couponHandlers.RegisterRoutes(r.Group("/api"))
//	err := httpapi.Run(ctx, r, cfg.HTTPAddr)
func NewRouter(opts ...RouterOption) *gin.Engine {
	cfg := &routerConfig{
		logger:        slog.Default(),
		errorStatuses: map[string]int{},
	}
	for _, opt := range opts {
		opt(cfg)
	}

	statusFor := func(code string) int {
		if s, ok := cfg.errorStatuses[code]; ok {
			return s
		}
		return http.StatusBadRequest
	}

	if os.Getenv(gin.EnvGinMode) == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	// gin trusts every proxy by default, so c.ClientIP() would take any
	// client's X-Forwarded-For at face value. Trust none until the service
	// names its proxies with r.SetTrustedProxies.
	_ = r.SetTrustedProxies(nil)
	if cfg.compress {
		r.Use(Compress())
	}
	r.Use(
		requestIDMiddleware(),
		recoveryMiddleware(cfg.logger),
		errorMiddleware(cfg.logger, statusFor),
	)
	if cfg.checkHosts {
		r.Use(AllowedHosts(cfg.allowedHosts...))
	}
	if cfg.sameOrigin {
		r.Use(SameOrigin())
	}
	// unknown routes answer in the error contract too; r.NoRoute replaces it
	r.NoRoute(func(c *gin.Context) { Fail(c, NotFound("not_found")) })
	return r
}

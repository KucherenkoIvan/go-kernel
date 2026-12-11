package httpapi

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/requestid"
)

// RateLimiter decides whether one more request for a key fits the limit.
// ratelimit.InMemory and ratelimit.Redis satisfy it.
type RateLimiter interface {
	Allow(ctx context.Context, key string) (allowed bool, retryAfter time.Duration)
}

type rateLimitConfig struct {
	shadow *slog.Logger
}

// RateLimitOption customizes RateLimit.
type RateLimitOption func(*rateLimitConfig)

// RateLimitShadow makes the middleware log the requests it would reject and
// let them through. Run a new limit this way first: the log shows who would
// have been cut off before anybody is.
func RateLimitShadow(logger *slog.Logger) RateLimitOption {
	return func(c *rateLimitConfig) { c.shadow = logger }
}

// RateLimit rejects the requests over the limit with 429 "rate_limited" and
// a Retry-After header, in seconds. key names the bucket a request counts
// against; a request with an empty key is not limited. Mount it on the
// routes that need it:
//
//	limiter := ratelimit.NewInMemory(ratelimit.Per(100, time.Minute))
//	api := r.Group("/api", httpapi.RateLimit(limiter, httpapi.ClientIP))
//
// Authentication goes first when the key is the caller's identity.
func RateLimit(limiter RateLimiter, key func(c *gin.Context) string, opts ...RateLimitOption) gin.HandlerFunc {
	cfg := &rateLimitConfig{}
	for _, opt := range opts {
		opt(cfg)
	}
	return func(c *gin.Context) {
		k := key(c)
		if k == "" {
			c.Next()
			return
		}
		allowed, retryAfter := limiter.Allow(c.Request.Context(), k)
		if allowed {
			c.Next()
			return
		}
		if cfg.shadow != nil {
			cfg.shadow.Warn("rate limit would reject the request",
				"method", c.Request.Method,
				"path", c.FullPath(),
				"key", k,
				"retryAfter", retryAfter.String(),
				"requestId", requestid.From(c.Request.Context()),
			)
			c.Next()
			return
		}
		c.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(retryAfter.Seconds())))))
		Fail(c, NewError(http.StatusTooManyRequests, "rate_limited", nil))
	}
}

// ClientIP is the RateLimit key for limits per client address. Behind a
// proxy every request has the proxy's address until the router is told to
// trust it: r.SetTrustedProxies.
func ClientIP(c *gin.Context) string {
	return c.ClientIP()
}

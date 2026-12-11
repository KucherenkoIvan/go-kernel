package httpapi_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/KucherenkoIvan/go-kernel/ratelimit"
)

func limitedRouter(limiter httpapi.RateLimiter, opts ...httpapi.RateLimitOption) *gin.Engine {
	r := httpapi.NewRouter(httpapi.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	byUser := func(c *gin.Context) string { return c.GetHeader("x-user") }
	api := r.Group("/api", httpapi.RateLimit(limiter, byUser, opts...))
	api.GET("/thing", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.GET("/open", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	return r
}

func TestRateLimit_RejectsOverTheLimitInTheErrorContract(t *testing.T) {
	r := limitedRouter(ratelimit.NewInMemory(ratelimit.Per(2, time.Hour)))
	alice := map[string]string{"x-user": "alice"}

	for i := range 2 {
		if w, _ := do(t, r, "GET", "/api/thing", alice); w.Code != http.StatusNoContent {
			t.Fatalf("request %d within the limit: status = %d", i+1, w.Code)
		}
	}
	w, body := do(t, r, "GET", "/api/thing", alice)
	if w.Code != http.StatusTooManyRequests || body.Error.Code != "rate_limited" || body.Error.RequestID == "" {
		t.Fatalf("over the limit: status = %d, body = %+v", w.Code, body)
	}
	if got := w.Header().Get("Retry-After"); got != "1800" {
		t.Fatalf("Retry-After = %q, want 1800: one token per half an hour", got)
	}

	// another key, a request without a key, and a route outside the group pass
	if w, _ := do(t, r, "GET", "/api/thing", map[string]string{"x-user": "bob"}); w.Code != http.StatusNoContent {
		t.Fatalf("bob was limited by alice's bucket: %d", w.Code)
	}
	if w, _ := do(t, r, "GET", "/api/thing", nil); w.Code != http.StatusNoContent {
		t.Fatalf("a request with an empty key was limited: %d", w.Code)
	}
	if w, _ := do(t, r, "GET", "/open", alice); w.Code != http.StatusNoContent {
		t.Fatalf("a route outside the group was limited: %d", w.Code)
	}
}

func TestRateLimit_ShadowLogsAndLetsThrough(t *testing.T) {
	var logs bytes.Buffer
	r := limitedRouter(ratelimit.NewInMemory(ratelimit.Per(1, time.Hour)),
		httpapi.RateLimitShadow(slog.New(slog.NewTextHandler(&logs, nil))))
	alice := map[string]string{"x-user": "alice"}

	for i := range 3 {
		if w, _ := do(t, r, "GET", "/api/thing", alice); w.Code != http.StatusNoContent {
			t.Fatalf("shadow mode rejected request %d: status = %d", i+1, w.Code)
		}
	}
	out := logs.String()
	if strings.Count(out, "rate limit would reject") != 2 || !strings.Contains(out, "key=alice") || !strings.Contains(out, "path=/api/thing") {
		t.Fatalf("want two would-reject lines for alice:\n%s", out)
	}
}

func TestClientIP_IgnoresForwardedHeadersUntilAProxyIsTrusted(t *testing.T) {
	r := httpapi.NewRouter(httpapi.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	r.GET("/", httpapi.RateLimit(ratelimit.NewInMemory(ratelimit.Per(1, time.Hour)), httpapi.ClientIP),
		func(c *gin.Context) { c.Status(http.StatusNoContent) })

	// one client cannot get a fresh bucket per request by inventing addresses
	if w, _ := do(t, r, "GET", "/", map[string]string{"X-Forwarded-For": "203.0.113.1"}); w.Code != http.StatusNoContent {
		t.Fatalf("first request: %d", w.Code)
	}
	if w, _ := do(t, r, "GET", "/", map[string]string{"X-Forwarded-For": "203.0.113.2"}); w.Code != http.StatusTooManyRequests {
		t.Fatalf("a spoofed X-Forwarded-For bought a new bucket: status = %d", w.Code)
	}
}

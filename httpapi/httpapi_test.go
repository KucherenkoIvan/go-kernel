package httpapi_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/auth"
	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/KucherenkoIvan/go-kernel/requestid"
)

type couponExhaustedError struct{ ddd.DomainError }

func (e *couponExhaustedError) Error() string { return "coupon_exhausted" }

type couponNotFoundError struct{ ddd.DomainError }

func (e *couponNotFoundError) Error() string { return "coupon_not_found" }

type quotaExceededError struct {
	ddd.DomainError
	limit string
}

func (e *quotaExceededError) Error() string { return "quota_exceeded" }

func (e *quotaExceededError) ErrorDetails() map[string]string {
	return map[string]string{"limit": e.limit}
}

func newRouter(t *testing.T) *gin.Engine {
	t.Helper()
	r := httpapi.NewRouter(
		httpapi.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		httpapi.WithErrorStatus("coupon_not_found", http.StatusNotFound),
	)
	r.GET("/ok", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"requestId": requestid.From(c.Request.Context())})
	})
	r.GET("/domain-error", func(c *gin.Context) { httpapi.Fail(c, &couponExhaustedError{}) })
	r.GET("/mapped-error", func(c *gin.Context) { httpapi.Fail(c, &couponNotFoundError{}) })
	r.GET("/wrapped-error", func(c *gin.Context) {
		httpapi.Fail(c, fmt.Errorf("select on 10.0.0.5:5432: %w", &couponNotFoundError{}))
	})
	r.GET("/detailed-error", func(c *gin.Context) {
		httpapi.Fail(c, fmt.Errorf("account 42 on 10.0.0.5: %w", &quotaExceededError{limit: "10"}))
	})
	r.GET("/http-error", func(c *gin.Context) {
		httpapi.Fail(c, httpapi.BadRequest("invalid_request", errors.New("field x is required")))
	})
	r.GET("/internal", func(c *gin.Context) {
		httpapi.Fail(c, errors.New("connection refused to 10.0.0.5:5432"))
	})
	r.GET("/panic", func(c *gin.Context) { panic("boom") })
	return r
}

func do(t *testing.T, r *gin.Engine, method, path string, header map[string]string) (*httptest.ResponseRecorder, httpapi.ErrorResponse) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var body httpapi.ErrorResponse
	if strings.Contains(w.Body.String(), `"error"`) {
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("bad error body %q: %v", w.Body.String(), err)
		}
	}
	return w, body
}

func TestRequestID_EchoedAndPropagated(t *testing.T) {
	r := newRouter(t)

	w, _ := do(t, r, "GET", "/ok", map[string]string{requestid.Header: "req-42"})
	if w.Header().Get(requestid.Header) != "req-42" {
		t.Errorf("response header = %q, want req-42", w.Header().Get(requestid.Header))
	}
	if !strings.Contains(w.Body.String(), "req-42") {
		t.Errorf("handler did not see the request id in context: %s", w.Body.String())
	}

	w, _ = do(t, r, "GET", "/ok", nil)
	if w.Header().Get(requestid.Header) == "" {
		t.Error("request id should be generated when absent")
	}
}

func TestDomainError_DefaultsTo400(t *testing.T) {
	w, body := do(t, newRouter(t), "GET", "/domain-error", nil)
	if w.Code != http.StatusBadRequest || body.Error.Code != "coupon_exhausted" {
		t.Fatalf("got %d %+v", w.Code, body)
	}
	if body.Error.RequestID == "" {
		t.Error("error body should carry the request id")
	}
}

func TestDomainError_WithErrorStatusMapping(t *testing.T) {
	w, body := do(t, newRouter(t), "GET", "/mapped-error", nil)
	if w.Code != http.StatusNotFound || body.Error.Code != "coupon_not_found" {
		t.Fatalf("got %d %+v", w.Code, body)
	}
}

func TestDomainError_WrappedKeepsCodeAndMapping(t *testing.T) {
	w, body := do(t, newRouter(t), "GET", "/wrapped-error", nil)
	if w.Code != http.StatusNotFound || body.Error.Code != "coupon_not_found" {
		t.Fatalf("got %d %+v", w.Code, body)
	}
	if strings.Contains(w.Body.String(), "10.0.0.5") {
		t.Error("wrapping text leaked to the client")
	}
}

func TestDomainError_DetailsGoNextToTheCode(t *testing.T) {
	w, body := do(t, newRouter(t), "GET", "/detailed-error", nil)
	if w.Code != http.StatusBadRequest || body.Error.Code != "quota_exceeded" {
		t.Fatalf("got %d %+v", w.Code, body)
	}
	if len(body.Error.Details) != 1 || body.Error.Details["limit"] != "10" {
		t.Errorf("details = %v, want limit=10", body.Error.Details)
	}
	if !strings.Contains(w.Body.String(), `"details":{"limit":"10"}`) {
		t.Errorf("body = %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "10.0.0.5") {
		t.Error("wrapping text leaked to the client")
	}
}

func TestErrorsWithoutDetails_HaveNoDetailsKey(t *testing.T) {
	for _, path := range []string{"/domain-error", "/http-error", "/internal"} {
		if w, _ := do(t, newRouter(t), "GET", path, nil); strings.Contains(w.Body.String(), "details") {
			t.Errorf("%s: body = %s, want no details key", path, w.Body.String())
		}
	}
}

func TestHTTPError_ExplicitStatus(t *testing.T) {
	w, body := do(t, newRouter(t), "GET", "/http-error", nil)
	if w.Code != http.StatusBadRequest || body.Error.Code != "invalid_request" {
		t.Fatalf("got %d %+v", w.Code, body)
	}
}

func TestInternalError_Masked(t *testing.T) {
	w, body := do(t, newRouter(t), "GET", "/internal", nil)
	if w.Code != http.StatusInternalServerError || body.Error.Code != "internal_error" {
		t.Fatalf("got %d %+v", w.Code, body)
	}
	if strings.Contains(w.Body.String(), "10.0.0.5") {
		t.Error("internal details leaked to the client")
	}
}

func TestUnknownRoute_UsesTheErrorContract(t *testing.T) {
	w, body := do(t, newRouter(t), "GET", "/no-such-route", nil)
	if w.Code != http.StatusNotFound || body.Error.Code != "not_found" || body.Error.RequestID == "" {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
}

func TestClientIP_IgnoresForwardedForByDefault(t *testing.T) {
	r := newRouter(t)
	r.GET("/ip", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
	w, _ := do(t, r, "GET", "/ip", map[string]string{"X-Forwarded-For": "203.0.113.7"})
	if strings.Contains(w.Body.String(), "203.0.113.7") {
		t.Fatalf("ClientIP took the client's X-Forwarded-For: %q", w.Body.String())
	}
}

func TestRequestID_MalformedIncomingIsReplaced(t *testing.T) {
	long := strings.Repeat("a", 500)
	w, _ := do(t, newRouter(t), "GET", "/ok", map[string]string{requestid.Header: long})
	got := w.Header().Get(requestid.Header)
	if got == "" || got == long {
		t.Fatalf("response id = %q, want a generated one", got)
	}
}

func TestPanic_Becomes500(t *testing.T) {
	w, body := do(t, newRouter(t), "GET", "/panic", nil)
	if w.Code != http.StatusInternalServerError || body.Error.Code != "internal_error" {
		t.Fatalf("got %d %+v", w.Code, body)
	}
}

// The auth pattern from the middleware guide, end to end: middleware verifies
// the token, puts a Principal into the request context, the handler reads it.
func TestAuthMiddleware_Pattern(t *testing.T) {
	r := httpapi.NewRouter(httpapi.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))

	authMiddleware := func(c *gin.Context) {
		if c.GetHeader("Authorization") != "Bearer valid-token" {
			httpapi.Fail(c, httpapi.Unauthorized("unauthenticated"))
			return
		}
		ctx := auth.WithPrincipal(c.Request.Context(), auth.Principal{UserID: "u-1", Roles: []string{"admin"}})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}

	authed := r.Group("/api", authMiddleware)
	authed.GET("/me", func(c *gin.Context) {
		p, ok := auth.PrincipalFrom(c.Request.Context())
		if !ok {
			httpapi.Fail(c, errors.New("principal must be set by middleware"))
			return
		}
		c.JSON(http.StatusOK, gin.H{"userId": p.UserID, "admin": p.HasRole("admin")})
	})

	w, body := do(t, r, "GET", "/api/me", nil)
	if w.Code != http.StatusUnauthorized || body.Error.Code != "unauthenticated" {
		t.Fatalf("without token: got %d %+v", w.Code, body)
	}

	w, _ = do(t, r, "GET", "/api/me", map[string]string{"Authorization": "Bearer valid-token"})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"userId":"u-1"`) {
		t.Fatalf("with token: got %d %s", w.Code, w.Body.String())
	}
}

// An htmx page configured to show error answers parses them as HTML, even
// JSON ones. The error body must not carry markup a domain error's details
// brought in from user input.
func TestErrorBody_EscapesMarkupInDetails(t *testing.T) {
	r := httpapi.NewRouter(httpapi.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	r.GET("/markup", func(c *gin.Context) {
		httpapi.Fail(c, &quotaExceededError{limit: `<img src=x onerror=alert(1)>&<script>`})
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/markup", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("got %d", w.Code)
	}
	if body := w.Body.String(); strings.ContainsAny(body, "<>&") {
		t.Fatalf("the error body carries raw markup: %s", body)
	}
	var resp httpapi.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error.Details["limit"] != `<img src=x onerror=alert(1)>&<script>` {
		t.Fatalf("the detail didn't survive the escaping: %v %q", err, resp.Error.Details["limit"])
	}
}

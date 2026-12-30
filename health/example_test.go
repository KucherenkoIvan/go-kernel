package health_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/KucherenkoIvan/go-kernel/health"
)

func Example() {
	checker := health.NewChecker(
		health.Check{Name: "database", Check: func(context.Context) error { return nil }},
		health.Check{Name: "broker", Check: func(context.Context) error { return errors.New("connection refused") }},
	)
	mux := http.NewServeMux()
	mux.Handle("GET /livez", health.Liveness())
	mux.Handle("GET /healthz", checker.Handler())

	for _, path := range []string{"/livez", "/healthz"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		fmt.Println(w.Code, w.Body)
	}
	// Output:
	// 200 ok
	// 503 {"status":"degraded","checks":{"broker":{"status":"down","error":"connection refused"},"database":{"status":"ok"}}}
}

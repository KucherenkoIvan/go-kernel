package health_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc/health/grpc_health_v1"

	"github.com/KucherenkoIvan/go-kernel/grpckit"
	"github.com/KucherenkoIvan/go-kernel/grpckit/grpckittest"
	"github.com/KucherenkoIvan/go-kernel/health"
)

func pass(context.Context) error { return nil }
func fail(context.Context) error { return errors.New("connection refused") }

func TestHandler_AllOK(t *testing.T) {
	checker := health.NewChecker(
		health.Check{Name: "postgres", Check: pass},
		health.Check{Name: "kafka", Check: pass},
	)

	w := httptest.NewRecorder()
	checker.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var report health.Report
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Status != health.StatusOK || len(report.Checks) != 2 {
		t.Fatalf("report = %+v", report)
	}
	// the 200 body still lists every registered check with its positive status
	for name, result := range report.Checks {
		if result.Status != health.StatusOK || result.Error != "" {
			t.Fatalf("check %s in a 200 report: %+v", name, result)
		}
	}
}

func TestHandler_DegradedWithDetails(t *testing.T) {
	checker := health.NewChecker(
		health.Check{Name: "postgres", Check: fail},
		health.Check{Name: "kafka", Check: pass},
	)

	w := httptest.NewRecorder()
	checker.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", w.Code)
	}
	var report health.Report
	_ = json.Unmarshal(w.Body.Bytes(), &report)
	if report.Status != health.StatusDegraded {
		t.Fatalf("report = %+v", report)
	}
	if report.Checks["postgres"].Error != "connection refused" || report.Checks["kafka"].Status != health.StatusOK {
		t.Fatalf("details missing: %+v", report.Checks)
	}
}

func TestLiveness_AlwaysOK(t *testing.T) {
	w := httptest.NewRecorder()
	health.Liveness().ServeHTTP(w, httptest.NewRequest("GET", "/livez", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
}

func TestRegisterGRPC_ReflectsAggregate(t *testing.T) {
	srv := grpckit.NewServer()
	health.NewChecker(health.Check{Name: "postgres", Check: fail}).RegisterGRPC(srv)
	client := grpc_health_v1.NewHealthClient(grpckittest.Serve(t, srv))

	resp, err := client.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetStatus() != grpc_health_v1.HealthCheckResponse_NOT_SERVING {
		t.Fatalf("status = %v, want NOT_SERVING", resp.GetStatus())
	}
}

func probe(t *testing.T, checker *health.Checker) (int, health.Report) {
	t.Helper()
	w := httptest.NewRecorder()
	checker.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	var report health.Report
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	return w.Code, report
}

// While Watch runs, a probe reads the last round: it does not run the checks.
func TestWatch_ProbesReadTheLastRound(t *testing.T) {
	var runs atomic.Int64
	var down atomic.Bool
	checker := health.NewChecker(health.Check{Name: "postgres", Check: func(context.Context) error {
		runs.Add(1)
		if down.Load() {
			return errors.New("connection refused")
		}
		return nil
	}})

	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() {
		stopped <- checker.Watch(ctx, health.WatchConfig{
			Interval: 20 * time.Millisecond,
			Logger:   slog.New(slog.NewTextHandler(&syncWriter{w: &logs}, nil)),
		})
	}()
	waitFor(t, func() bool { return runs.Load() >= 2 })

	before := runs.Load()
	for range 200 {
		if code, _ := probe(t, checker); code != http.StatusOK {
			t.Fatalf("status = %d", code)
		}
	}
	if extra := runs.Load() - before; extra > 20 {
		t.Fatalf("200 probes ran the check %d more times: they must read the snapshot", extra)
	}

	// the next round sees the failure, the one after it the recovery
	down.Store(true)
	waitFor(t, func() bool { code, _ := probe(t, checker); return code == http.StatusServiceUnavailable })
	if _, report := probe(t, checker); report.Checks["postgres"].Error != "connection refused" {
		t.Fatalf("report = %+v", report)
	}
	down.Store(false)
	waitFor(t, func() bool { code, _ := probe(t, checker); return code == http.StatusOK })

	cancel()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not stop")
	}

	// every change is logged once
	out := logs.String()
	if strings.Count(out, "check went down") != 1 || strings.Count(out, "check recovered") != 1 {
		t.Fatalf("log lines:\n%s", out)
	}

	// without a running Watch the probe runs the checks again
	before = runs.Load()
	probe(t, checker)
	if runs.Load() != before+1 {
		t.Fatal("after Watch stopped, a probe must run the checks itself")
	}
}

func TestDrain_ReadinessOffLivenessOn(t *testing.T) {
	var runs atomic.Int64
	checker := health.NewChecker(health.Check{Name: "postgres", Check: func(context.Context) error {
		runs.Add(1)
		return nil
	}})
	srv := grpckit.NewServer()
	checker.RegisterGRPC(srv)
	client := grpc_health_v1.NewHealthClient(grpckittest.Serve(t, srv))

	if code, _ := probe(t, checker); code != http.StatusOK {
		t.Fatalf("before Drain: status = %d", code)
	}
	before := runs.Load()
	checker.Drain()

	code, report := probe(t, checker)
	if code != http.StatusServiceUnavailable || report.Status != health.StatusShuttingDown {
		t.Fatalf("after Drain: status = %d, report = %+v", code, report)
	}
	resp, err := client.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetStatus() != grpc_health_v1.HealthCheckResponse_NOT_SERVING {
		t.Fatalf("grpc status = %v, want NOT_SERVING", resp.GetStatus())
	}
	if runs.Load() != before {
		t.Fatal("a draining checker must not run the checks")
	}

	w := httptest.NewRecorder()
	health.Liveness().ServeHTTP(w, httptest.NewRequest("GET", "/livez", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("liveness after Drain = %d: a draining process must not be restarted", w.Code)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in 5s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// A check that ignores its context must not freeze the last "ok": the report
// turns degraded while the round hangs, and Watch still stops with ctx.
func TestWatch_ARoundThatHangsTurnsTheReportDegraded(t *testing.T) {
	health.SetCheckTimeout(t, 20*time.Millisecond)
	var rounds atomic.Int32
	hanging, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	checker := health.NewChecker(health.Check{Name: "postgres", Check: func(context.Context) error {
		if rounds.Add(1) == 2 {
			close(hanging)
			<-release // ignores ctx
		}
		return nil
	}})

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() {
		stopped <- checker.Watch(ctx, health.WatchConfig{
			Interval: 10 * time.Millisecond,
			Logger:   slog.New(slog.NewTextHandler(&syncWriter{w: &bytes.Buffer{}}, nil)),
		})
	}()
	<-hanging // the first round is done: a probe before that would run the check itself
	waitFor(t, func() bool { code, _ := probe(t, checker); return code == http.StatusServiceUnavailable })
	_, report := probe(t, checker)
	if report.Checks["health-watch"].Status != "down" || report.Checks["postgres"].Status != health.StatusOK {
		t.Fatalf("report = %+v, want the last known checks plus a health-watch entry", report)
	}

	cancel()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not stop while a check was hanging")
	}
}

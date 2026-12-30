// Package health answers the health probes of a load balancer or an
// orchestrator such as Kubernetes, over HTTP and gRPC, and says which dependency
// is down.
//
// There are two questions, and a service needs both answers:
//
//   - liveness, is the process up ([Liveness]): when not, the orchestrator
//     restarts it. No dependency is checked, since a restart wouldn't repair a
//     database;
//   - readiness, can it do its work ([Checker.Handler]): when not, it gets no
//     traffic. Every [Check] of the service's dependencies has to pass.
//
// A check has 5 seconds and has to respect its context. By default every probe
// runs all checks at the same time; with [Checker.Watch] they run on a timer
// instead, and a probe reads the last result. The readiness report has the text
// of each check's error: don't show it to the public.
//
// Make a Checker with [NewChecker]. Its methods may be called from several
// goroutines, and so are the checks. A Checker without checks is ready until
// [Checker.Drain].
// A failed check is not returned as an error, it is in the [Report].
//
// The module is at v0: a minor version may change this API.
package health

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"sync"
	"time"
)

// Check is one named dependency diagnosis, e.g.
//
//	health.Check{Name: "postgres", Check: db.Ping}
type Check struct {
	Name  string
	Check func(ctx context.Context) error
}

// checkTimeout bounds each individual check; a variable for tests.
var checkTimeout = 5 * time.Second

// overdueCheck is the entry Watch adds to the report while a round has not
// finished long after the check timeout.
const overdueCheck = "health-watch"

const (
	StatusOK       = "ok"
	StatusDegraded = "degraded"
	// StatusShuttingDown is reported after Drain, whatever the checks say.
	StatusShuttingDown = "shutting_down"
)

// Report is the aggregate diagnosis.
type Report struct {
	Status string                 `json:"status"` // "ok" | "degraded" | "shutting_down"
	Checks map[string]CheckResult `json:"checks"`
}

// CheckResult is what one check found.
type CheckResult struct {
	Status string `json:"status"`          // "ok" | "down"
	Error  string `json:"error,omitempty"` // present when down
}

// Checker runs the registered checks in parallel with a per-check timeout.
type Checker struct {
	checks []Check

	mu       sync.RWMutex
	watched  *Report // the last round of a running Watch; nil without one
	draining bool
}

// NewChecker makes a checker of the given dependencies. Their names must differ:
// of two checks with one name the report shows one.
func NewChecker(checks ...Check) *Checker {
	return &Checker{checks: checks}
}

// Run diagnoses all dependencies.
func (c *Checker) Run(ctx context.Context) Report {
	report := Report{Status: StatusOK, Checks: make(map[string]CheckResult, len(c.checks))}

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, check := range c.checks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
			defer cancel()

			result := CheckResult{Status: StatusOK}
			if err := check.Check(checkCtx); err != nil {
				result = CheckResult{Status: "down", Error: err.Error()}
			}

			mu.Lock()
			defer mu.Unlock()
			report.Checks[check.Name] = result
			if result.Status != StatusOK {
				report.Status = StatusDegraded
			}
		}()
	}
	wg.Wait()
	return report
}

// Current is what the probes answer with. After Drain it reports
// StatusShuttingDown without running anything. While Watch is running it
// returns the last round's report. Otherwise it runs the checks, as Run does.
func (c *Checker) Current(ctx context.Context) Report {
	c.mu.RLock()
	watched, draining := c.watched, c.draining
	c.mu.RUnlock()

	if draining {
		report := Report{Status: StatusShuttingDown, Checks: map[string]CheckResult{}}
		if watched != nil {
			report.Checks = maps.Clone(watched.Checks)
		}
		return report
	}
	if watched != nil {
		return Report{Status: watched.Status, Checks: maps.Clone(watched.Checks)}
	}
	return c.Run(ctx)
}

// Drain turns readiness off for good: from now on the probes report
// StatusShuttingDown (HTTP 503, gRPC NOT_SERVING), and Liveness still
// answers 200. Call it when shutdown begins, before the listeners close, so
// the load balancer stops sending traffic while the service can still
// answer: app.Options{OnShutdown: checker.Drain, ShutdownDelay: ...}.
func (c *Checker) Drain() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.draining = true
}

// WatchConfig configures Watch.
type WatchConfig struct {
	// Interval between rounds. Default 10s.
	Interval time.Duration
	// Logger receives one line when a check goes down and one when it
	// recovers. Defaults to slog.Default().
	Logger *slog.Logger
}

// Watch runs the checks every Interval until ctx is cancelled, and makes the
// probes answer from the last round instead of running the checks
// themselves. A probe then costs nothing and returns at once even when a
// dependency hangs, a burst of probe requests cannot load the dependencies,
// and every change of a check's status is logged once. A dependency that
// fails is reported at most Interval plus the check timeout later.
//
// A check that ignores its context and never returns would freeze the last
// round's answer. Watch notices a round that is not done after twice the
// check timeout: until that round ends the report is degraded and carries a
// "health-watch" entry that says so.
//
// Blocks; always returns nil. Until the first round ends, and after Watch
// returns, the probes run the checks themselves. Wire it as an app.Adapter:
//
//	app.Adapter{Name: "health", Run: func(ctx context.Context) error {
//		return checker.Watch(ctx, health.WatchConfig{})
//	}}
func (c *Checker) Watch(ctx context.Context, cfg WatchConfig) error {
	if cfg.Interval <= 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	defer c.setWatched(nil)

	ticker := time.NewTicker(cfg.Interval)
	defer ticker.Stop()
	var previous map[string]CheckResult
	for {
		report, ok := c.round(ctx, cfg.Logger, previous)
		if !ok {
			return nil // a round cut short by the shutdown would report every check down
		}
		logChanges(cfg.Logger, previous, report.Checks)
		previous = report.Checks
		c.setWatched(&report)

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// round runs the checks once. While they are overdue it publishes a degraded
// report built from the previous round. Reports false when ctx was cancelled
// before the round ended.
func (c *Checker) round(ctx context.Context, logger *slog.Logger, previous map[string]CheckResult) (Report, bool) {
	result := make(chan Report, 1)
	go func() { result <- c.Run(ctx) }()

	overdue := time.NewTimer(2 * checkTimeout)
	defer overdue.Stop()
	for {
		select {
		case report := <-result:
			return report, ctx.Err() == nil
		case <-ctx.Done():
			return Report{}, false
		case <-overdue.C:
			text := "the checks did not finish within " + (2 * checkTimeout).String() + ": one of them ignores its context"
			logger.Error("health: " + text)
			stale := Report{Status: StatusDegraded, Checks: maps.Clone(previous)}
			if stale.Checks == nil {
				stale.Checks = map[string]CheckResult{}
			}
			stale.Checks[overdueCheck] = CheckResult{Status: "down", Error: text}
			c.setWatched(&stale)
		}
	}
}

func (c *Checker) setWatched(report *Report) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.watched = report
}

// logChanges logs the checks whose status differs from the previous round;
// on the first round, the ones that are down.
func logChanges(logger *slog.Logger, previous, current map[string]CheckResult) {
	for name, result := range current {
		before, known := previous[name]
		switch {
		case result.Status != StatusOK && (!known || before.Status == StatusOK):
			logger.Warn("health: check went down", "check", name, "error", result.Error)
		case result.Status == StatusOK && known && before.Status != StatusOK:
			logger.Info("health: check recovered", "check", name)
		}
	}
}

// Handler serves the detailed diagnosis: 200 when all checks pass,
// 503 + the same JSON report when degraded or shutting down. Wire it as the
// readiness probe.
//
//	r.GET("/healthz", gin.WrapH(checker.Handler()))
func (c *Checker) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		report := c.Current(r.Context())
		status := http.StatusOK
		if report.Status != StatusOK {
			status = http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(report)
	})
}

// Liveness always answers 200 — "the process is up", also after Drain. Wire
// it as the liveness probe.
//
//	r.GET("/livez", gin.WrapH(health.Liveness()))
func Liveness() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
}

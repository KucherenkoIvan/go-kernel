package app_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KucherenkoIvan/go-kernel/app"
)

type order struct {
	mu    sync.Mutex
	items []string
}

func (o *order) add(s string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.items = append(o.items, s)
}

func blockUntilCancel(o *order, name string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		<-ctx.Done()
		o.add("run-done:" + name)
		return nil
	}
}

func closer(o *order, name string) func(ctx context.Context) error {
	return func(context.Context) error {
		o.add("close:" + name)
		return nil
	}
}

func TestRun_ErrorShutsEverythingDown_ClosesInReverse(t *testing.T) {
	o := &order{}
	boom := errors.New("boom")

	err := app.Run(context.Background(),
		app.Adapter{Name: "db", Close: closer(o, "db")},
		app.Adapter{Name: "worker", Run: blockUntilCancel(o, "worker"), Close: closer(o, "worker")},
		app.Adapter{Name: "failing", Run: func(ctx context.Context) error {
			time.Sleep(10 * time.Millisecond)
			return boom
		}},
	)

	if !errors.Is(err, boom) {
		t.Fatalf("run error not propagated: %v", err)
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	want := []string{"run-done:worker", "close:worker", "close:db"}
	if len(o.items) != len(want) {
		t.Fatalf("got %v, want %v", o.items, want)
	}
	for i := range want {
		if o.items[i] != want[i] {
			t.Fatalf("wrong order: got %v, want %v", o.items, want)
		}
	}
}

func TestRun_ContextCancelIsGraceful(t *testing.T) {
	o := &order{}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()

	err := app.Run(ctx,
		app.Adapter{Name: "worker", Run: blockUntilCancel(o, "worker")},
	)
	if err != nil {
		t.Fatalf("graceful shutdown must return nil, got %v", err)
	}
}

func TestRun_CloseErrorsAreReported(t *testing.T) {
	closeErr := errors.New("close failed")
	err := app.Run(context.Background(),
		app.Adapter{Name: "db", Close: func(context.Context) error { return closeErr }},
		app.Adapter{Name: "oneshot", Run: func(ctx context.Context) error { return nil }},
	)
	if !errors.Is(err, closeErr) {
		t.Fatalf("close error not reported: %v", err)
	}
}

func TestRunWith_InjectedLogger(t *testing.T) {
	var defaultOut, injectedOut bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&defaultOut, nil)))
	t.Cleanup(func() { slog.SetDefault(orig) })

	ctx, cancel := context.WithCancel(context.Background())
	o := &order{}
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()
	err := app.RunWith(ctx, app.Options{Logger: slog.New(slog.NewTextHandler(&injectedOut, nil))},
		app.Adapter{Name: "worker", Run: blockUntilCancel(o, "worker"), Close: closer(o, "worker")},
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"adapter started", "adapter stopped", "adapter closed"} {
		if !strings.Contains(injectedOut.String(), want) {
			t.Errorf("injected logger misses %q:\n%s", want, injectedOut.String())
		}
	}
	if defaultOut.Len() != 0 {
		t.Errorf("slog.Default() must stay silent with an injected logger, got:\n%s", defaultOut.String())
	}
}

func TestRunWith_NilLoggerIsDefault(t *testing.T) {
	var defaultOut bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&defaultOut, nil)))
	t.Cleanup(func() { slog.SetDefault(orig) })

	err := app.RunWith(context.Background(), app.Options{},
		app.Adapter{Name: "oneshot", Run: func(context.Context) error { return nil }},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(defaultOut.String(), "adapter stopped") {
		t.Fatalf("nil Logger must log through slog.Default(), got:\n%s", defaultOut.String())
	}
}

// The shutdown order: OnShutdown first, then the adapters keep serving for
// ShutdownDelay, then they are told to stop.
func TestRunWith_ShutdownDelayKeepsAdaptersRunningAfterOnShutdown(t *testing.T) {
	const delay = 150 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())

	var onShutdownAt, stoppedAt time.Time
	var servedAfterShutdown atomic.Bool
	notified := make(chan struct{})

	started := make(chan struct{})
	go func() {
		<-started
		cancel()
	}()

	err := app.RunWith(ctx, app.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnShutdown:    func() { onShutdownAt = time.Now(); close(notified) },
		ShutdownDelay: delay,
	},
		app.Adapter{Name: "server", Run: func(ctx context.Context) error {
			close(started)
			<-notified
			servedAfterShutdown.Store(ctx.Err() == nil) // still serving right after OnShutdown
			<-ctx.Done()
			stoppedAt = time.Now()
			return nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !servedAfterShutdown.Load() {
		t.Fatal("the adapter was stopped before the delay began")
	}
	if got := stoppedAt.Sub(onShutdownAt); got < delay {
		t.Fatalf("the adapter was stopped %s after OnShutdown, want at least %s", got, delay)
	}
}

// An adapter failure stops the others at once: there is nobody left to
// drain, so neither the hook nor the delay applies.
func TestRunWith_AdapterFailureSkipsOnShutdownAndDelay(t *testing.T) {
	var called atomic.Bool
	begin := time.Now()
	err := app.RunWith(context.Background(), app.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnShutdown:    func() { called.Store(true) },
		ShutdownDelay: time.Minute,
	},
		app.Adapter{Name: "worker", Run: func(ctx context.Context) error { <-ctx.Done(); return nil }},
		app.Adapter{Name: "failing", Run: func(context.Context) error { return errors.New("boom") }},
	)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if called.Load() {
		t.Fatal("OnShutdown was called for an adapter failure")
	}
	if took := time.Since(begin); took > 10*time.Second {
		t.Fatalf("shutdown took %s: the delay must not apply", took)
	}
}

// An adapter that fails during the delay ends the delay.
func TestRunWith_AdapterFailureDuringDelayEndsIt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	notified := make(chan struct{})
	started := make(chan struct{})
	go func() {
		<-started
		cancel()
	}()

	begin := time.Now()
	err := app.RunWith(ctx, app.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnShutdown:    func() { close(notified) },
		ShutdownDelay: time.Minute,
	},
		app.Adapter{Name: "failing", Run: func(context.Context) error {
			close(started)
			<-notified
			return errors.New("boom")
		}},
	)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(begin); took > 10*time.Second {
		t.Fatalf("shutdown took %s: a failure during the delay must end it", took)
	}
}

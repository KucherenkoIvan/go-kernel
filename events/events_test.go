package events_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/ddd/dddtest"
	"github.com/KucherenkoIvan/go-kernel/events"
	"github.com/KucherenkoIvan/go-kernel/requestid"
)

type recorder struct {
	mu   sync.Mutex
	seen []string
}

func (r *recorder) handler(name string, eventNames ...string) events.Handler {
	return events.Handler{
		Name:   name,
		Events: eventNames,
		Handle: func(_ context.Context, e ddd.DomainEvent) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.seen = append(r.seen, name+":"+e.EventName())
			return nil
		},
	}
}

func (r *recorder) wait(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		r.mu.Lock()
		if len(r.seen) >= n {
			out := append([]string(nil), r.seen...)
			r.mu.Unlock()
			return out
		}
		r.mu.Unlock()
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %d events", n)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func runPublisher(t *testing.T, pub *events.ChannelPublisher) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = pub.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = pub.Close(context.Background())
	})
}

func TestPublish_AfterCommitOnly(t *testing.T) {
	rec := &recorder{}
	pub := events.NewChannelPublisher(events.WithLogger(discardLogger()))
	pub.Subscribe(rec.handler("h"))
	runPublisher(t, pub)

	txm := &dddtest.FakeTxManager{}

	// committed tx → delivered
	err := txm.WithinTx(context.Background(), func(tx ddd.Transaction) error {
		return pub.Publish(context.Background(), tx, ddd.NewEvent("CouponUsedEvent", 1))
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.wait(t, 1); got[0] != "h:CouponUsedEvent" {
		t.Fatalf("got %v", got)
	}

	// rolled-back tx → no ghost events
	boom := errors.New("boom")
	_ = txm.WithinTx(context.Background(), func(tx ddd.Transaction) error {
		_ = pub.Publish(context.Background(), tx, ddd.NewEvent("GhostEvent", 2))
		return boom
	})
	time.Sleep(50 * time.Millisecond)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.seen) != 1 {
		t.Fatalf("rolled-back event was delivered: %v", rec.seen)
	}
}

func TestPublish_NoTransactionIsImmediate(t *testing.T) {
	rec := &recorder{}
	pub := events.NewChannelPublisher(events.WithLogger(discardLogger()))
	pub.Subscribe(rec.handler("h"))
	runPublisher(t, pub)

	if err := pub.Publish(context.Background(), ddd.NoTransaction, ddd.NewEvent("PingEvent", 1)); err != nil {
		t.Fatal(err)
	}
	rec.wait(t, 1)
}

func TestSubscribe_EventNameFilter(t *testing.T) {
	rec := &recorder{}
	pub := events.NewChannelPublisher(events.WithLogger(discardLogger()))
	pub.Subscribe(rec.handler("used-only", "CouponUsedEvent"))
	pub.Subscribe(rec.handler("all"))
	runPublisher(t, pub)

	_ = pub.Publish(context.Background(), ddd.NoTransaction,
		ddd.NewEvent("CouponUsedEvent", 1), ddd.NewEvent("CouponCreatedEvent", 2))

	got := rec.wait(t, 3) // used-only sees 1, all sees 2
	counts := map[string]int{}
	for _, s := range got {
		counts[s]++
	}
	if counts["used-only:CouponUsedEvent"] != 1 || counts["used-only:CouponCreatedEvent"] != 0 ||
		counts["all:CouponUsedEvent"] != 1 || counts["all:CouponCreatedEvent"] != 1 {
		t.Fatalf("got %v", got)
	}
}

func TestHandlerPanicAndError_DoNotStopThePublisher(t *testing.T) {
	rec := &recorder{}
	pub := events.NewChannelPublisher(events.WithLogger(discardLogger()))
	pub.Subscribe(events.Handler{Name: "panicky", Handle: func(context.Context, ddd.DomainEvent) error { panic("boom") }})
	pub.Subscribe(events.Handler{Name: "failing", Handle: func(context.Context, ddd.DomainEvent) error { return errors.New("nope") }})
	pub.Subscribe(rec.handler("ok"))
	runPublisher(t, pub)

	_ = pub.Publish(context.Background(), ddd.NoTransaction, ddd.NewEvent("E", 1))
	if got := rec.wait(t, 1); got[0] != "ok:E" {
		t.Fatalf("got %v", got)
	}
}

func TestClose_DrainsPending(t *testing.T) {
	rec := &recorder{}
	pub := events.NewChannelPublisher(events.WithLogger(discardLogger()))
	pub.Subscribe(rec.handler("h"))
	// no Run — events stay buffered until Close drains them

	_ = pub.Publish(context.Background(), ddd.NoTransaction, ddd.NewEvent("E1", 1), ddd.NewEvent("E2", 2))
	if err := pub.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.seen) != 2 {
		t.Fatalf("Close did not drain: %v", rec.seen)
	}
}

func TestHandler_SeesThePublishersRequestID(t *testing.T) {
	pub := events.NewChannelPublisher(events.WithLogger(discardLogger()))
	got := make(chan string, 1)
	pub.Subscribe(events.Handler{
		Name: "request-id",
		Handle: func(ctx context.Context, _ ddd.DomainEvent) error {
			got <- requestid.From(ctx)
			return nil
		},
	})
	runPublisher(t, pub)

	ctx := requestid.With(context.Background(), "req-42")
	if err := pub.Publish(ctx, ddd.NoTransaction, ddd.NewEvent("OrderPlaced", struct{}{})); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-got:
		if id != "req-42" {
			t.Fatalf("handler saw request id %q, want req-42", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handler never ran")
	}
}

func TestWithDeadLetter_RetriesThenHandsTheEventOver(t *testing.T) {
	rec := &recorder{}
	dead := make(chan events.DeadLetter, 4)
	deadRequestIDs := make(chan string, 4)
	pub := events.NewChannelPublisher(events.WithLogger(discardLogger()),
		events.WithDeadLetter(3, func(ctx context.Context, d events.DeadLetter) {
			deadRequestIDs <- requestid.From(ctx)
			dead <- d
		}))

	var mu sync.Mutex
	runs := map[string]int{}
	count := func(name string) int {
		mu.Lock()
		defer mu.Unlock()
		runs[name]++
		return runs[name]
	}
	pub.Subscribe(events.Handler{Name: "flaky", Events: []string{"Order"}, Handle: func(context.Context, ddd.DomainEvent) error {
		if count("flaky") < 3 {
			return errors.New("serialization conflict")
		}
		return nil
	}})
	pub.Subscribe(events.Handler{Name: "broken", Events: []string{"Order"}, Handle: func(context.Context, ddd.DomainEvent) error {
		count("broken")
		return errors.New("table is gone")
	}})
	pub.Subscribe(events.Handler{Name: "buggy", Events: []string{"Order"}, Handle: func(context.Context, ddd.DomainEvent) error {
		count("buggy")
		panic("nil map")
	}})
	pub.Subscribe(rec.handler("healthy", "Order"))
	runPublisher(t, pub)

	ctx := requestid.With(context.Background(), "req-dead-7")
	if err := pub.Publish(ctx, ddd.NoTransaction, ddd.NewEvent("Order", 42)); err != nil {
		t.Fatal(err)
	}
	rec.wait(t, 1) // the handlers after the failing ones still ran

	got := map[string]events.DeadLetter{}
	for range 2 {
		select {
		case d := <-dead:
			got[d.Handler] = d
			if id := <-deadRequestIDs; id != "req-dead-7" {
				t.Errorf("dead-letter handler saw request id %q", id)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("dead letters so far: %v", got)
		}
	}
	if d := got["broken"]; d.Attempts != 3 || d.Err == nil || d.Err.Error() != "table is gone" || d.Event.EventName() != "Order" {
		t.Errorf("broken handler: %+v", d)
	}
	if d := got["buggy"]; d.Attempts != 1 || d.Err == nil {
		t.Errorf("a panic must be dead-lettered at once, without a second run: %+v", d)
	}

	mu.Lock()
	defer mu.Unlock()
	if runs["flaky"] != 3 || runs["broken"] != 3 || runs["buggy"] != 1 {
		t.Fatalf("handler runs = %v, want flaky 3 (then success), broken 3, buggy 1", runs)
	}
	select {
	case d := <-dead:
		t.Fatalf("a handler that succeeded on a retry was dead-lettered: %+v", d)
	default:
	}
}

// Without the option nothing changes: one run, the error is logged.
func TestHandlerError_IsNotRetriedByDefault(t *testing.T) {
	runs := make(chan struct{}, 8)
	pub := events.NewChannelPublisher(events.WithLogger(discardLogger()))
	pub.Subscribe(events.Handler{Name: "broken", Handle: func(context.Context, ddd.DomainEvent) error {
		runs <- struct{}{}
		return errors.New("boom")
	}})
	rec := &recorder{}
	pub.Subscribe(rec.handler("after"))
	runPublisher(t, pub)

	_ = pub.Publish(context.Background(), ddd.NoTransaction, ddd.NewEvent("E", 1))
	rec.wait(t, 1)
	if len(runs) != 1 {
		t.Fatalf("the failing handler ran %d times, want 1", len(runs))
	}
}

func TestWithDeadLetter_PanicInTheCallbackDoesNotStopThePublisher(t *testing.T) {
	pub := events.NewChannelPublisher(events.WithLogger(discardLogger()),
		events.WithDeadLetter(1, func(context.Context, events.DeadLetter) { panic("callback bug") }))
	pub.Subscribe(events.Handler{Name: "broken", Handle: func(context.Context, ddd.DomainEvent) error {
		return errors.New("boom")
	}})
	rec := &recorder{}
	pub.Subscribe(rec.handler("after"))
	runPublisher(t, pub)

	_ = pub.Publish(context.Background(), ddd.NoTransaction, ddd.NewEvent("E1", 1), ddd.NewEvent("E2", 2))
	rec.wait(t, 2)
}

// Shutdown must not fail the event in hand: the handler's context stays
// alive when Run's context is cancelled.
func TestRun_ShutdownDoesNotCancelTheHandlerInHand(t *testing.T) {
	pub := events.NewChannelPublisher(events.WithLogger(discardLogger()))
	started := make(chan struct{})
	proceed := make(chan struct{})
	result := make(chan error, 1)
	pub.Subscribe(events.Handler{Name: "slow", Handle: func(ctx context.Context, _ ddd.DomainEvent) error {
		close(started)
		<-proceed
		result <- ctx.Err()
		return nil
	}})

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = pub.Run(ctx) }()

	_ = pub.Publish(context.Background(), ddd.NoTransaction, ddd.NewEvent("E", 1))
	<-started
	cancel() // shutdown begins while the handler is working
	close(proceed)

	if err := <-result; err != nil {
		t.Fatalf("the handler's context was cancelled by the shutdown: %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after the handler finished")
	}
}

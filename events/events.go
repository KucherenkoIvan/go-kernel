// Package events delivers events inside one process: one part of a service
// publishes that something happened, and others react to it later, on another
// goroutine.
//
// An event published inside a database transaction is delivered only after the
// transaction commits. After a rollback nothing is delivered, and no handler
// sees data that isn't committed yet. The transaction is a token of package ddd
// ([ddd.Transaction]), which the clients of packages postgres and sqlite make.
//
// Delivery is in memory and at most once: an event that is waiting when the
// process dies is lost, and one whose handler fails is only logged, unless
// [WithDeadLetter] says more. That suits a reaction inside the service, such as
// updating a statistic. For an event that must arrive, or that another service
// needs, use package outbox.
//
// Make a publisher with [NewChannelPublisher], then call [ChannelPublisher.Subscribe]
// for every handler, then start [ChannelPublisher.Run] in a goroutine. After that
// [ChannelPublisher.Publish] may be called from several goroutines. The handlers
// run one after another, so a slow one holds up the rest; only when the queue is
// full do they also run on the goroutine that publishes ([WithBuffer]). At the end cancel Run's
// context, wait until it returns, and call [ChannelPublisher.Close], which
// delivers what is left.
//
// The module is at v0: a minor version may change this API.
package events

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync/atomic"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/requestid"
)

// Producer publishes events. Code that depends on it instead of on
// [ChannelPublisher] can get another way of delivery, or a fake in a test.
type Producer interface {
	Publish(ctx context.Context, tx ddd.Transaction, events ...ddd.DomainEvent) error
}

// Handler is a subscription — a policy or a projector adapter.
type Handler struct {
	// Name identifies the handler in logs.
	Name string
	// Events filters by event name; empty means all events.
	Events []string
	// Handle processes one event. Errors are logged, not retried —
	// handlers that need retries manage them internally, or the publisher
	// is built WithDeadLetter.
	Handle func(ctx context.Context, event ddd.DomainEvent) error
}

func (h Handler) matches(eventName string) bool {
	return len(h.Events) == 0 || slices.Contains(h.Events, eventName)
}

const defaultBuffer = 1024

// ChannelPublisher is the in-process Producer implementation: a buffered Go
// channel with a dispatch loop. Wire it as an app.Adapter:
//
//	pub := events.NewChannelPublisher(events.WithLogger(logger))
//	// features subscribe their policies/projectors, then:
//	app.Adapter{Name: "events", Run: pub.Run, Close: pub.Close}
type ChannelPublisher struct {
	logger      *slog.Logger
	ch          chan queued
	handlers    []Handler
	closed      atomic.Bool
	maxAttempts int // 1 without WithDeadLetter
	onDead      func(ctx context.Context, dead DeadLetter)
}

// DeadLetter is an event one handler gave up on.
type DeadLetter struct {
	// Handler is the Name of the handler that failed. The other handlers of
	// the event are not affected.
	Handler string
	Event   ddd.DomainEvent
	// Err is the last error, or the panic.
	Err error
	// Attempts is how many times the handler ran.
	Attempts int
}

// queued is an event waiting for the dispatch loop, with the request id of
// the request that published it: the loop runs on its own context, and the
// handler's logs should still carry the id.
type queued struct {
	event     ddd.DomainEvent
	requestID string
}

func (q queued) context(ctx context.Context) context.Context {
	if q.requestID == "" {
		return ctx
	}
	return requestid.With(ctx, q.requestID)
}

// Option customizes NewChannelPublisher.
type Option func(*ChannelPublisher)

// WithLogger sets the logger for handler errors. Defaults to slog.Default().
func WithLogger(logger *slog.Logger) Option {
	return func(p *ChannelPublisher) { p.logger = logger }
}

// WithBuffer sets the queue size (default 1024). When the buffer is full,
// Publish dispatches inline instead of blocking: the handlers then run on
// the publishing goroutine, ahead of the events still queued and at the
// same time as the dispatch loop.
func WithBuffer(n int) Option {
	return func(p *ChannelPublisher) { p.ch = make(chan queued, n) }
}

// WithDeadLetter is the in-process counterpart of a dead-letter topic. A
// handler that returns an error is run again, up to maxAttempts times in
// all, and an event that still fails is handed to onDead, which decides
// where it goes: a table, a log, the outbox. A handler that panics is not
// run again.
//
// The retries follow each other without a pause, since a pause would stall
// the dispatch loop and, when the buffer is full, the publishing request.
// They cover the failures that pass by themselves, such as a serialization
// conflict; an outage outlasts them and its events end in onDead. onDead
// runs where the handlers run: on the dispatch loop, and on a publishing
// goroutine when the buffer is full, possibly both at once. Keep it fast and
// safe to call concurrently.
//
// Delivery stays in memory: events queued when the process dies are lost
// with or without this option.
func WithDeadLetter(maxAttempts int, onDead func(ctx context.Context, dead DeadLetter)) Option {
	return func(p *ChannelPublisher) {
		p.maxAttempts = max(1, maxAttempts)
		p.onDead = onDead
	}
}

// NewChannelPublisher makes a publisher. It delivers nothing until Run.
func NewChannelPublisher(opts ...Option) *ChannelPublisher {
	p := &ChannelPublisher{
		logger:      slog.Default(),
		ch:          make(chan queued, defaultBuffer),
		maxAttempts: 1,
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// Subscribe registers a handler. Call it before Run:
// subscriptions are not synchronized against a running publisher.
func (p *ChannelPublisher) Subscribe(h Handler) {
	p.handlers = append(p.handlers, h)
}

// Publish implements Producer. Inside a transaction, delivery waits for the
// commit; with ddd.NoTransaction it is enqueued immediately.
func (p *ChannelPublisher) Publish(ctx context.Context, tx ddd.Transaction, events ...ddd.DomainEvent) error {
	if len(events) == 0 {
		return nil
	}
	ddd.AfterCommit(ctx, tx, func(ctx context.Context) {
		for _, e := range events {
			p.enqueue(ctx, e)
		}
	})
	return nil
}

func (p *ChannelPublisher) enqueue(ctx context.Context, e ddd.DomainEvent) {
	if p.closed.Load() {
		p.logger.Warn("channel publisher is closed, dropping event", "event", e.EventName())
		return
	}
	select {
	case p.ch <- queued{event: e, requestID: requestid.From(ctx)}:
	default:
		// Never block the publisher: a full buffer during shutdown would
		// deadlock against the draining order. Dispatch inline instead.
		p.logger.Warn("channel publisher buffer full, dispatching inline", "event", e.EventName())
		p.dispatch(ctx, e)
	}
}

// Run dispatches events until ctx is cancelled. Blocks; always returns nil.
// The handlers' context is not cancelled with ctx: an event taken off the
// queue as the shutdown begins is handled to the end, not failed halfway.
// Close delivers what is still queued.
func (p *ChannelPublisher) Run(ctx context.Context) error {
	handlerCtx := context.WithoutCancel(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case q := <-p.ch:
			p.dispatch(q.context(handlerCtx), q.event)
		}
	}
}

// Close drains the remaining events and stops accepting new ones. In the
// app adapter list the publisher is registered before the servers, so it
// drains after all in-flight requests have finished publishing.
func (p *ChannelPublisher) Close(ctx context.Context) error {
	p.closed.Store(true)
	for {
		select {
		case q := <-p.ch:
			p.dispatch(q.context(ctx), q.event)
		default:
			return nil
		}
	}
}

func (p *ChannelPublisher) dispatch(ctx context.Context, e ddd.DomainEvent) {
	for _, h := range p.handlers {
		if !h.matches(e.EventName()) {
			continue
		}
		p.dispatchOne(ctx, h, e)
	}
}

func (p *ChannelPublisher) dispatchOne(ctx context.Context, h Handler, e ddd.DomainEvent) {
	for attempt := 1; ; attempt++ {
		panicked, err := p.handle(ctx, h, e)
		if err == nil {
			return
		}
		if !panicked && attempt < p.maxAttempts {
			p.logger.Warn("event handler failed, will retry",
				"handler", h.Name, "event", e.EventName(), "attempt", attempt, "error", err)
			continue
		}
		if !panicked { // the panic is logged where it is caught, with its stack
			p.logger.Error("event handler failed",
				"handler", h.Name, "event", e.EventName(), "error", err)
		}
		p.dead(ctx, DeadLetter{Handler: h.Name, Event: e, Err: err, Attempts: attempt})
		return
	}
}

// handle runs the handler once, turning a panic into an error.
func (p *ChannelPublisher) handle(ctx context.Context, h Handler, e ddd.DomainEvent) (panicked bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			p.logger.Error("panic in event handler",
				"handler", h.Name, "event", e.EventName(),
				"panic", r, "stack", string(debug.Stack()))
			panicked, err = true, fmt.Errorf("panic in event handler: %v", r)
		}
	}()
	return false, h.Handle(ctx, e)
}

func (p *ChannelPublisher) dead(ctx context.Context, dead DeadLetter) {
	if p.onDead == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			p.logger.Error("panic in dead-letter handler",
				"handler", dead.Handler, "event", dead.Event.EventName(),
				"panic", r, "stack", string(debug.Stack()))
		}
	}()
	p.onDead(ctx, dead)
}

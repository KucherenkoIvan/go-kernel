// Package app runs a service from start to shutdown: it starts the parts of the
// service together, stops them on a signal or when one of them fails, and then
// releases what they used, in reverse order.
//
// A part is an [Adapter]: a server or a worker has a Run function, a database
// pool has only a Close function. Use the package in main. A command that does
// one thing and exits doesn't need it.
//
// Run and Close get a context. Run has to return when its context is cancelled;
// nothing bounds the wait for it but a second signal. All the Close functions
// together have 15 seconds until their context ends.
//
// [Run] and [RunWith] take over SIGINT and SIGTERM for the whole process, so
// call one of them, once at a time. They return the first error of
// a Run and every error of a Close, joined and each with its adapter's name, so
// [errors.Is] finds the cause. An error of a second Run is lost.
//
// The module is at v0: a minor version may change this API.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"
)

// Adapter is one part of the service: an HTTP or gRPC server, a worker, a
// connection pool. Run and Close may each be nil: a server usually has only
// Run, a pool only Close.
type Adapter struct {
	// Name identifies the adapter in logs and error messages.
	Name string
	// Run blocks until ctx is cancelled (servers, workers). Returning an
	// error shuts the whole service down; returning nil earlier ends only
	// this adapter. Nil when there is nothing to run.
	Run func(ctx context.Context) error
	// Close releases resources. Called after every Run has returned, in
	// reverse registration order — register dependencies (db) before their
	// dependents (servers). Nil when there is nothing to release.
	Close func(ctx context.Context) error
}

// closeTimeout bounds the total cleanup phase.
const closeTimeout = 15 * time.Second

// Options configures RunWith. The zero value is Run's behavior.
type Options struct {
	// Logger receives the lifecycle lines (adapter started/stopped/closed,
	// the shutdown signal); nil is slog.Default().
	Logger *slog.Logger
	// OnShutdown is called once when a signal or ctx begins the shutdown,
	// before the adapters are told to stop. It is the place to turn
	// readiness off: health.Checker.Drain. It is not called when an adapter
	// failure begins the shutdown, since the adapters are stopping already.
	OnShutdown func()
	// ShutdownDelay keeps the adapters running for that long after
	// OnShutdown. A load balancer needs the time to see the failing
	// readiness probe and stop sending traffic; without it the listeners
	// close while requests are still on their way. Set it a little above
	// the probe period times its failure threshold. Zero stops the adapters
	// at once. A second signal during the delay kills the process.
	ShutdownDelay time.Duration
}

// Run starts all adapters and blocks until SIGINT/SIGTERM, ctx cancellation,
// or the first Run error — then waits for every Run to return and calls
// Close in reverse registration order. Returns the joined run and close
// errors; nil on a clean shutdown.
//
// Shutdown is two-stage: once it has begun, for any of those reasons, the
// signal handler is released, so the next SIGINT/SIGTERM terminates the
// process with the signal's default action — the way out of a Run or Close
// that hangs. See RunWith for the logger option.
//
//	err := app.Run(ctx,
//		app.Adapter{Name: "postgres", Close: func(context.Context) error { db.Close(); return nil }},
//		app.Adapter{Name: "events", Run: pub.Run, Close: pub.Close},
//		app.Adapter{Name: "http", Run: func(ctx context.Context) error { return httpapi.Run(ctx, r, cfg.HTTPAddr) }},
//		app.Adapter{Name: "grpc", Run: func(ctx context.Context) error { return grpckit.Run(ctx, srv, cfg.GRPCAddr) }},
//	)
func Run(ctx context.Context, adapters ...Adapter) error {
	return RunWith(ctx, Options{}, adapters...)
}

// RunWith is Run configured by opts.
func RunWith(ctx context.Context, opts Options, adapters ...Adapter) error {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	// Only the first signal is ours. signal.Stop restores the default action
	// unless the program registered its own handler for the signal, in which
	// case later signals go there.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)

	// The adapters do not stop with ctx directly: a shutdown by ctx goes
	// through the same OnShutdown and ShutdownDelay as one by a signal.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()

	g, gctx := errgroup.WithContext(runCtx)
	// shutdown begun by an adapter failure releases the handler too
	releaseOnShutdown := context.AfterFunc(gctx, func() { signal.Stop(sigs) })
	defer releaseOnShutdown()
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		select {
		case sig := <-sigs:
			signal.Stop(sigs)
			logger.Info("shutting down; signal again to force quit", "signal", sig.String())
		case <-ctx.Done():
			signal.Stop(sigs)
		case <-gctx.Done():
			return
		}
		if opts.OnShutdown != nil {
			opts.OnShutdown()
		}
		if opts.ShutdownDelay > 0 {
			logger.Info("adapters keep running until the delay passes", "delay", opts.ShutdownDelay.String())
			select {
			case <-time.After(opts.ShutdownDelay):
			case <-gctx.Done(): // an adapter failed meanwhile
			}
		}
		cancel()
	}()

	for _, a := range adapters {
		if a.Run == nil {
			continue
		}
		g.Go(func() error {
			logger.Info("adapter started", "adapter", a.Name)
			if err := a.Run(gctx); err != nil {
				return fmt.Errorf("%s: %w", a.Name, err)
			}
			logger.Info("adapter stopped", "adapter", a.Name)
			return nil
		})
	}
	runErr := g.Wait()
	signal.Stop(sigs) // released before any Close, whatever ended the Run phase
	cancel()
	<-watcherDone // OnShutdown never runs next to a Close

	closeCtx, cancelClose := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancelClose()
	errs := []error{runErr}
	for i := len(adapters) - 1; i >= 0; i-- {
		a := adapters[i]
		if a.Close == nil {
			continue
		}
		if err := a.Close(closeCtx); err != nil {
			errs = append(errs, fmt.Errorf("closing %s: %w", a.Name, err))
		} else {
			logger.Info("adapter closed", "adapter", a.Name)
		}
	}
	return errors.Join(errs...)
}

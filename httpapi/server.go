package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// shutdownTimeout bounds how long in-flight requests may finish after the
// context is cancelled; then their connections are closed. A var so tests
// can shrink it.
var shutdownTimeout = 10 * time.Second

// readHeaderTimeout bounds how long a client may take to send its request
// headers. Without it a client that trickles headers holds its connection
// forever.
const readHeaderTimeout = 10 * time.Second

// idleTimeout closes a keep-alive connection that sends no next request.
const idleTimeout = 2 * time.Minute

// Run listens on TCP addr and serves until ctx is cancelled, then shuts down
// gracefully. Blocks; see Serve for the lifecycle and return values.
func Run(ctx context.Context, handler http.Handler, addr string) error {
	if addr == "" {
		addr = ":http"
	}
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("httpapi: listen %s: %w", addr, err)
	}
	return Serve(ctx, handler, lis)
}

// Serve is Run on a listener the caller has already opened — a Unix socket,
// an inherited fd, a port picked by the OS. Blocks until ctx is cancelled,
// then shuts down gracefully: in-flight requests get shutdownTimeout (10s)
// to finish and Serve returns nil. Requests still running after that have
// their connections closed, which cancels their contexts, and Serve returns
// an error; it does not wait for those handlers, so handlers must return
// when their request context is cancelled.
//
// Serve owns lis and closes it when it returns. If serving fails while ctx
// is live, the error is returned at once.
func Serve(ctx context.Context, handler http.Handler, lis net.Listener) error {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(lis) }()

	select {
	case err := <-errCh:
		return fmt.Errorf("httpapi: serve %s: %w", lis.Addr(), err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()

		err := srv.Shutdown(shutdownCtx)
		if err != nil {
			_ = srv.Close() // the requests that outlived the bound
			err = fmt.Errorf("httpapi: shutdown: requests still running after %s: %w", shutdownTimeout, err)
		}
		if serveErr := <-errCh; err == nil && !errors.Is(serveErr, http.ErrServerClosed) {
			err = serveErr
		}
		return err
	}
}

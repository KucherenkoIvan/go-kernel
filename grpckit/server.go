// Package grpckit makes gRPC servers and clients that treat errors, panics and
// request ids in one way.
//
// A server from [NewServer] does this for unary and streaming calls:
//
//   - a domain error, an expected business error made with package ddd, reaches
//     the client as a status with the error's code, such as "coupon_exhausted";
//   - a gRPC status that a handler returns passes unchanged;
//   - any other error, and a panic, is logged, and the client gets only the
//     status Internal with the text "internal error";
//   - a call whose own context ended gets Canceled or DeadlineExceeded;
//   - every call has a request id in its context, from the metadata
//     "x-request-id" or a new one, by which its log lines can be found.
//
// A client from [Connect] sends the request id of its context along, and turns
// such a status back into a domain error, a [RemoteDomainError].
//
// The servers and connections are grpc-go's own types: services are registered on
// them and called as usual. A client in another language works too: the code is
// the reason of a google.rpc.ErrorInfo in the status's details, with the domain
// "ddd". A connection is plaintext until options say otherwise.
//
// Use the package when both ends are yours. For a server that has to answer with
// statuses of its own, plain grpc-go is simpler.
//
// Servers and connections may be used from several goroutines. Options are read
// once, by the function that takes them. A failure to listen or to serve is
// wrapped, so [errors.Is] finds the cause.
//
// The module is at v0: a minor version may change this API.
package grpckit

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
)

type serverConfig struct {
	logger             *slog.Logger
	errorCodes         map[string]codes.Code
	unaryInterceptors  []grpc.UnaryServerInterceptor
	streamInterceptors []grpc.StreamServerInterceptor
	grpcOptions        []grpc.ServerOption
}

// ServerOption customizes NewServer.
type ServerOption func(*serverConfig)

// WithLogger sets the logger for handler errors and panics.
// Defaults to slog.Default().
func WithLogger(logger *slog.Logger) ServerOption {
	return func(c *serverConfig) { c.logger = logger }
}

// WithErrorCode maps a domain error code to a gRPC status code, e.g.
//
//	grpckit.WithErrorCode("coupon_not_found", codes.NotFound)
//
// Unmapped domain errors default to codes.FailedPrecondition. It panics on
// codes.OK: gRPC has no failed call with that code, so the handler's error
// would reach the client as a success with an empty response.
func WithErrorCode(domainCode string, grpcCode codes.Code) ServerOption {
	if grpcCode == codes.OK {
		panic(fmt.Sprintf("grpckit: WithErrorCode(%q, codes.OK): a domain error cannot be sent as a success", domainCode))
	}
	return func(c *serverConfig) { c.errorCodes[domainCode] = grpcCode }
}

// WithUnaryInterceptor appends a custom interceptor (auth, rate limiting,
// metrics, ...) after the standard chain. May be given multiple times;
// interceptors run in the order they were added.
//
// The standard chain stays outermost, so custom interceptors get its
// guarantees for free: their panics are recovered, they see the request id
// in context, and domain errors they return are encoded into rich statuses
// like any handler error.
func WithUnaryInterceptor(i grpc.UnaryServerInterceptor) ServerOption {
	return func(c *serverConfig) { c.unaryInterceptors = append(c.unaryInterceptors, i) }
}

// WithStreamInterceptor is WithUnaryInterceptor for streaming RPCs, with the
// same guarantees: the stream it receives already carries the request id in
// its Context, and its panics and errors go through the standard chain.
// Interceptors that apply to every RPC (auth, metrics) are registered with
// both options.
func WithStreamInterceptor(i grpc.StreamServerInterceptor) ServerOption {
	return func(c *serverConfig) { c.streamInterceptors = append(c.streamInterceptors, i) }
}

// WithGRPCOptions passes options through to grpc.NewServer, after the
// standard chain: keepalive, credentials, message size and stream limits,
// stats handlers. May be given multiple times.
//
// Interceptors go through WithUnaryInterceptor / WithStreamInterceptor, not
// here: a grpc.UnaryInterceptor or grpc.StreamInterceptor passed here runs
// outside the standard chain, without its guarantees.
func WithGRPCOptions(opts ...grpc.ServerOption) ServerOption {
	return func(c *serverConfig) { c.grpcOptions = append(c.grpcOptions, opts...) }
}

// NewServer creates a *grpc.Server with the standard interceptor chain.
// Register generated services on it as usual, then start it with Run (TCP)
// or Serve (any listener).
func NewServer(opts ...ServerOption) *grpc.Server {
	cfg := &serverConfig{
		logger:     slog.Default(),
		errorCodes: map[string]codes.Code{},
	}
	for _, opt := range opts {
		opt(cfg)
	}

	codeFor := func(code string) codes.Code {
		if c, ok := cfg.errorCodes[code]; ok {
			return c
		}
		return codes.FailedPrecondition
	}

	unary := append(
		[]grpc.UnaryServerInterceptor{serverInterceptor(cfg.logger, codeFor)},
		cfg.unaryInterceptors...,
	)
	stream := append(
		[]grpc.StreamServerInterceptor{streamServerInterceptor(cfg.logger, codeFor)},
		cfg.streamInterceptors...,
	)
	return grpc.NewServer(append([]grpc.ServerOption{
		grpc.ChainUnaryInterceptor(unary...),
		grpc.ChainStreamInterceptor(stream...),
	}, cfg.grpcOptions...)...)
}

// shutdownTimeout bounds how long in-flight RPCs may finish after the
// context is cancelled; then their connections are closed and contexts
// cancelled. A var so tests can shrink it.
var shutdownTimeout = 10 * time.Second

// Run listens on TCP addr and serves until ctx is cancelled, then stops
// gracefully. Blocks; see Serve for the lifecycle and return values.
func Run(ctx context.Context, srv *grpc.Server, addr string) error {
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("grpckit: listen %s: %w", addr, err)
	}
	return Serve(ctx, srv, lis)
}

// Serve is Run on a listener the caller has already opened — a Unix socket,
// a named pipe, an inherited fd. Blocks until ctx is cancelled, then stops
// gracefully: in-flight RPCs get shutdownTimeout (10s) to finish; then their
// connections are closed and their contexts cancelled, and Serve waits for
// the handlers to return, so handlers must return when their ctx is
// cancelled. Returns nil after a cancel.
//
// Serve owns both lis and srv: it closes lis and stops srv when it returns,
// so each *grpc.Server goes to exactly one Serve call. If serving fails
// while ctx is live — the listener breaks, or srv is stopped from outside —
// Serve hard-stops srv and returns the error at once.
func Serve(ctx context.Context, srv *grpc.Server, lis net.Listener) error {
	addr := lis.Addr().String()
	served := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			stopGracefully(srv)
		case <-served:
			srv.Stop() // close already-accepted connections too
		}
	}()

	err := srv.Serve(lis)
	close(served)
	<-stopped
	if ctx.Err() != nil {
		return nil
	}
	if err == nil { // srv.Serve returns nil when srv is stopped from outside
		err = grpc.ErrServerStopped
	}
	return fmt.Errorf("grpckit: serve %s: %w", addr, err)
}

// stopGracefully is GracefulStop with a shutdownTimeout grace period; after
// it, Stop cancels the remaining RPCs and GracefulStop still waits for their
// handlers to return.
func stopGracefully(srv *grpc.Server) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.GracefulStop()
	}()

	timer := time.NewTimer(shutdownTimeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		srv.Stop() // closes the connections GracefulStop is waiting on
		<-done
	}
}

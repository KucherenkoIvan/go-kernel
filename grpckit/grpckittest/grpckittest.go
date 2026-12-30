// Package grpckittest connects a gRPC client to a server inside a test, without
// a network.
//
// [Serve] is all of it. It uses the connection that grpckit.Connect makes, so
// the test sees the errors and the request ids that a real client would. It is
// no benchmark, and nothing in it tests TLS or a listener.
//
// A test, with the service of its own contract:
//
//	func TestEcho(t *testing.T) {
//		server := grpckit.NewServer()
//		examplev1.RegisterEchoServiceServer(server, echo{})
//		client := examplev1.NewEchoServiceClient(grpckittest.Serve(t, server))
//
//		answer, err := client.Echo(t.Context(), &examplev1.EchoRequest{Message: "hello"})
//		...
//	}
//
// Call it from the test's own goroutine; the connection that it returns may be
// used from several. The module is at v0: a minor version may change this API.
package grpckittest

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	"github.com/KucherenkoIvan/go-kernel/grpckit"
)

// Serve starts srv on an in-memory listener and, unlike grpckit.Serve, returns
// immediately with a client connection created through grpckit.Connect — the
// standard client chain (request-id, error decoding) included, so tests
// exercise exactly what production runs. Server and connection are cleaned up
// automatically.
//
//	srv := grpckit.NewServer(grpckit.WithLogger(discard))
//	couponsv1.RegisterCouponServiceServer(srv, controller)
//	client := couponsv1.NewCouponServiceClient(grpckittest.Serve(t, srv))
func Serve(tb testing.TB, srv *grpc.Server, extra ...grpc.DialOption) *grpc.ClientConn {
	tb.Helper()

	lis := bufconn.Listen(1 << 20)
	go srv.Serve(lis) //nolint:errcheck
	tb.Cleanup(srv.Stop)

	opts := append([]grpc.DialOption{
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
	}, extra...)

	conn, err := grpckit.Connect("passthrough:///bufnet", opts...)
	if err != nil {
		tb.Fatalf("grpckittest: connect: %v", err)
	}
	tb.Cleanup(func() { _ = conn.Close() })
	return conn
}

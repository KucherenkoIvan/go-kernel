package grpckit

import (
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// Connect creates a client connection with the standard interceptor chain.
// Wrap it with a generated client: request ids and domain errors are taken
// care of for unary and streaming calls. Connect itself opens nothing, the
// first call does.
//
//	conn := grpckit.MustConnect(cfg.CouponsGRPCURL)
//	client := couponsv1.NewCouponServiceClient(conn)
//
// target is any gRPC name: "host:port", "dns:///host:port", or
// "unix:///abs/path" for a server on a Unix socket (see Serve).
//
// The connection is plaintext. For TLS pass
// grpc.WithTransportCredentials(creds), which replaces that.
func Connect(target string, extra ...grpc.DialOption) (*grpc.ClientConn, error) {
	opts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithChainUnaryInterceptor(clientInterceptor()),
		grpc.WithChainStreamInterceptor(streamClientInterceptor()),
	}, extra...)

	conn, err := grpc.NewClient(target, opts...)
	if err != nil {
		return nil, fmt.Errorf("grpckit: connect %s: %w", target, err)
	}
	return conn, nil
}

// MustConnect is Connect that panics on error — for use in main().
func MustConnect(target string, extra ...grpc.DialOption) *grpc.ClientConn {
	conn, err := Connect(target, extra...)
	if err != nil {
		panic(err)
	}
	return conn
}

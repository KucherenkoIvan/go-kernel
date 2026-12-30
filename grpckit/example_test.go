package grpckit_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	examplev1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/grpc/example/v1"
	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/grpckit"
)

type emptyMessageError struct{ ddd.DomainError }

func (*emptyMessageError) Error() string { return "empty_message" }

// exampleEcho implements the service that protoc generated from its contract.
type exampleEcho struct {
	examplev1.UnimplementedEchoServiceServer
}

func (exampleEcho) Echo(_ context.Context, r *examplev1.EchoRequest) (*examplev1.EchoResponse, error) {
	if r.GetMessage() == "" {
		return nil, &emptyMessageError{}
	}
	return &examplev1.EchoResponse{Message: r.GetMessage()}, nil
}

func Example() {
	ctx, cancel := context.WithCancel(context.Background())
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	server := grpckit.NewServer(grpckit.WithErrorCode("empty_message", codes.InvalidArgument))
	examplev1.RegisterEchoServiceServer(server, exampleEcho{})
	stopped := make(chan error)
	go func() { stopped <- grpckit.Serve(ctx, server, lis) }()

	conn, err := grpckit.Connect(lis.Addr().String())
	if err != nil {
		log.Fatal(err)
	}
	client := examplev1.NewEchoServiceClient(conn)

	answer, err := client.Echo(ctx, &examplev1.EchoRequest{Message: "hello"})
	fmt.Println(answer.GetMessage(), err)

	_, err = client.Echo(ctx, &examplev1.EchoRequest{})
	var refused *grpckit.RemoteDomainError
	if errors.As(err, &refused) {
		fmt.Println(refused.Code, status.Code(err))
	}

	_ = conn.Close()
	cancel()
	fmt.Println(<-stopped)
	// Output:
	// hello <nil>
	// empty_message InvalidArgument
	// <nil>
}

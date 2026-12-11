package grpckit_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	examplev1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/grpc/example/v1"
	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/grpckit"
	"github.com/KucherenkoIvan/go-kernel/grpckit/grpckittest"
)

type quotaExceededError struct {
	ddd.DomainError
	details map[string]string
}

func (e *quotaExceededError) Error() string                   { return "quota_exceeded" }
func (e *quotaExceededError) ErrorDetails() map[string]string { return e.details }

// detailsFailure is the error the details server answers a message with.
func detailsFailure(message string) error {
	switch message {
	case "quota":
		return fmt.Errorf("account 42 on 10.0.0.5: %w", &quotaExceededError{details: map[string]string{"limit": "10", "unit": "requests"}})
	case "huge":
		return &quotaExceededError{details: map[string]string{"dump": strings.Repeat("x", 8000)}}
	case "binary":
		return &quotaExceededError{details: map[string]string{"key": "\xff\xfe"}}
	case "downstream":
		// What a use case returns after a call to another service failed.
		return fmt.Errorf("asking billing: %w", &grpckit.RemoteDomainError{
			Code:    "invoice_overdue",
			Details: map[string]string{"invoice": "inv-7"},
			Status:  status.New(codes.FailedPrecondition, "invoice_overdue"),
		})
	}
	return nil
}

type detailsServer struct {
	examplev1.UnimplementedEchoServiceServer
}

func (detailsServer) Echo(_ context.Context, req *examplev1.EchoRequest) (*examplev1.EchoResponse, error) {
	if err := detailsFailure(req.GetMessage()); err != nil {
		return nil, err
	}
	return &examplev1.EchoResponse{Message: req.GetMessage()}, nil
}

func (detailsServer) EchoStream(req *examplev1.EchoStreamRequest, stream grpc.ServerStreamingServer[examplev1.EchoStreamResponse]) error {
	if err := stream.Send(&examplev1.EchoStreamResponse{Message: req.GetMessage()}); err != nil {
		return err
	}
	return detailsFailure(req.GetMessage())
}

func setupDetails(t *testing.T) (examplev1.EchoServiceClient, *syncBuffer) {
	t.Helper()

	logs := &syncBuffer{}
	srv := grpckit.NewServer(
		grpckit.WithLogger(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))),
		grpckit.WithErrorCode("quota_exceeded", codes.ResourceExhausted),
	)
	examplev1.RegisterEchoServiceServer(srv, detailsServer{})
	return examplev1.NewEchoServiceClient(grpckittest.Serve(t, srv)), logs
}

func remoteError(t *testing.T, err error) *grpckit.RemoteDomainError {
	t.Helper()
	var remote *grpckit.RemoteDomainError
	if !errors.As(err, &remote) {
		t.Fatalf("want a RemoteDomainError, got %v", err)
	}
	return remote
}

func TestEcho_DomainErrorDetailsCrossTheWire(t *testing.T) {
	client, logs := setupDetails(t)

	_, err := client.Echo(context.Background(), &examplev1.EchoRequest{Message: "quota"})
	remote := remoteError(t, err)
	if remote.Code != "quota_exceeded" || status.Code(err) != codes.ResourceExhausted {
		t.Errorf("code %q status %v, want quota_exceeded ResourceExhausted", remote.Code, status.Code(err))
	}
	if len(remote.Details) != 2 || remote.Details["limit"] != "10" || remote.Details["unit"] != "requests" {
		t.Errorf("details = %v, want limit=10 unit=requests", remote.Details)
	}
	if text := status.Convert(err).Message(); text != "quota_exceeded" {
		t.Errorf("status message = %q: the wrapping text or the details leaked into it", text)
	}
	if !strings.Contains(logs.String(), "limit:10") {
		t.Errorf("the server's log has no details:\n%s", logs.String())
	}
}

func TestEchoStream_DomainErrorDetailsCrossTheWire(t *testing.T) {
	client, _ := setupDetails(t)

	stream, err := client.EchoStream(context.Background(), &examplev1.EchoStreamRequest{Message: "quota"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatalf("first message: %v", err)
	}
	_, err = stream.Recv()
	if remote := remoteError(t, err); remote.Code != "quota_exceeded" || remote.Details["limit"] != "10" {
		t.Errorf("stream ended with %q %v, want quota_exceeded with limit=10", remote.Code, remote.Details)
	}
}

func TestEcho_DomainErrorWithoutDetailsHasNone(t *testing.T) {
	client, _ := setup(t)

	_, err := client.Echo(context.Background(), &examplev1.EchoRequest{Message: "forbidden"})
	if remote := remoteError(t, err); remote.Details != nil {
		t.Errorf("details = %v, want nil", remote.Details)
	}
}

// Details that would break the status must not cost the client the code.
func TestEcho_DetailsThatCannotBeSentAreLeftOut(t *testing.T) {
	for _, message := range []string{"huge", "binary"} {
		t.Run(message, func(t *testing.T) {
			client, logs := setupDetails(t)

			_, err := client.Echo(context.Background(), &examplev1.EchoRequest{Message: message})
			remote := remoteError(t, err)
			if remote.Code != "quota_exceeded" || status.Code(err) != codes.ResourceExhausted {
				t.Errorf("code %q status %v, want quota_exceeded ResourceExhausted", remote.Code, status.Code(err))
			}
			if remote.Details != nil {
				t.Errorf("details = %d entries, want none", len(remote.Details))
			}
			if !strings.Contains(logs.String(), `level=WARN msg="domain error details not sent"`) {
				t.Errorf("no warning in the server's log:\n%s", logs.String())
			}
		})
	}
}

// A domain error another service answered with was written for this
// service. Returned to this service's own client, its code travels on and
// its details stay here.
func TestEcho_DownstreamDetailsStopAtTheCaller(t *testing.T) {
	client, logs := setupDetails(t)

	_, err := client.Echo(context.Background(), &examplev1.EchoRequest{Message: "downstream"})
	remote := remoteError(t, err)
	if remote.Code != "invoice_overdue" {
		t.Errorf("code = %q, want invoice_overdue", remote.Code)
	}
	if remote.Details != nil {
		t.Errorf("details = %v: the downstream service's details went to this service's client", remote.Details)
	}
	if strings.Contains(logs.String(), "inv-7") {
		t.Errorf("the downstream details are in this service's log as sent:\n%s", logs.String())
	}
}

func TestRemoteDomainError_HasNoDetailsForTransports(t *testing.T) {
	remote := &grpckit.RemoteDomainError{Code: "invoice_overdue", Details: map[string]string{"invoice": "inv-7"}}
	if got := ddd.DomainErrorDetails(fmt.Errorf("asking billing: %w", remote)); got != nil {
		t.Errorf("ddd.DomainErrorDetails = %v, want nil", got)
	}
}

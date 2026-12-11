package grpckit

import (
	"fmt"
	"unicode/utf8"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/KucherenkoIvan/go-kernel/ddd"
)

// errorInfoDomain marks an ErrorInfo detail as carrying a ddd domain error.
const errorInfoDomain = "ddd"

// RemoteDomainError is a domain error received over gRPC. It embeds
// ddd.DomainError, so ddd.IsDomainError keeps working across service
// boundaries; callers branch on Code:
//
//	var remote *grpckit.RemoteDomainError
//	if errors.As(err, &remote) && remote.Code == "coupon_exhausted" { ... }
type RemoteDomainError struct {
	ddd.DomainError
	Code string // the domain error code, e.g. "coupon_exhausted"
	// Details are what the error said about itself besides the code
	// (ddd.DomainErrorDetails on the server); nil when it said nothing.
	Details map[string]string
	Status  *status.Status
}

func (e *RemoteDomainError) Error() string { return e.Code }

// ErrorDetails makes the details travel on with the code when this error
// is returned to the service's own clients (ddd.DomainErrorDetails).
func (e *RemoteDomainError) ErrorDetails() map[string]string { return e.Details }

// GRPCStatus makes status.FromError / status.Code see through this error.
func (e *RemoteDomainError) GRPCStatus() *status.Status { return e.Status }

// maxDetailsSize bounds a domain error's details, keys and values together.
// They travel in the status trailer, which proxies limit to a few kilobytes
// of headers; a status that does not fit reaches the client as a transport
// failure, without the code.
const maxDetailsSize = 2048

// detailsProblem says why details cannot be sent, or "" when they can. A
// protobuf string must be valid UTF-8: one that is not would fail the whole
// status.
func detailsProblem(details map[string]string) string {
	size := 0
	for k, v := range details {
		if !utf8.ValidString(k) || !utf8.ValidString(v) {
			return "not valid UTF-8"
		}
		size += len(k) + len(v)
	}
	if size > maxDetailsSize {
		return fmt.Sprintf("%d bytes, over the limit of %d", size, maxDetailsSize)
	}
	return ""
}

// encodeDomainError is the status a domain error goes out as: an ErrorInfo
// detail carries its code and details. By the ddd convention the code is
// the error's Error(); text wrapped around it is not sent.
func encodeDomainError(code string, details map[string]string, codeFor func(code string) codes.Code) error {
	st := status.New(codeFor(code), code)
	if detailed, dErr := st.WithDetails(&errdetails.ErrorInfo{
		Reason:   code,
		Domain:   errorInfoDomain,
		Metadata: details,
	}); dErr == nil {
		st = detailed
	}
	return st.Err()
}

// encodeError converts a handler error that is no domain error into a gRPC
// status: it is masked as codes.Internal so internals never leak to
// clients; existing statuses pass through.
func encodeError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := status.FromError(err); ok {
		return err
	}
	return status.Error(codes.Internal, "internal error")
}

// decodeError restores a RemoteDomainError from a status produced by
// encodeDomainError; other errors are returned as-is.
func decodeError(err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.Domain == errorInfoDomain {
			remote := &RemoteDomainError{Code: info.Reason, Status: st}
			if len(info.Metadata) > 0 {
				remote.Details = info.Metadata
			}
			return remote
		}
	}
	return err
}

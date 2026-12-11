package grpckit

import (
	"fmt"
	"unicode/utf8"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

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
	// The server wrote them for this caller: when the error is returned to
	// this service's own clients the code travels on and the details do
	// not.
	Details map[string]string
	Status  *status.Status
}

func (e *RemoteDomainError) Error() string { return e.Code }

// GRPCStatus makes status.FromError / status.Code see through this error.
func (e *RemoteDomainError) GRPCStatus() *status.Status { return e.Status }

// maxStatusSize bounds the encoded status of a domain error that has
// details. The status travels base64-encoded in a trailer, and a peer or a
// proxy that limits headers to 8 KiB refuses a larger one: the client then
// gets a transport failure without the code.
const maxStatusSize = 4096

// domainStatus is the status a domain error goes out as: an ErrorInfo
// detail carries its code and details. By the ddd convention the code is
// the error's Error(); text wrapped around it is not sent.
//
// Details that cannot be sent are left out and detailsProblem says why. A
// codeErr means not even the code could be encoded (it is not valid UTF-8):
// the client gets a plain status and cannot tell it is a domain error.
func domainStatus(code string, details map[string]string, grpcCode codes.Code) (st *status.Status, detailsProblem string, codeErr error) {
	plain := status.New(grpcCode, code)
	withInfo := func(metadata map[string]string) (*status.Status, error) {
		return plain.WithDetails(&errdetails.ErrorInfo{
			Reason:   code,
			Domain:   errorInfoDomain,
			Metadata: metadata,
		})
	}

	if len(details) > 0 {
		full, err := withInfo(details)
		switch {
		case err != nil:
			detailsProblem = unsendable(details, err)
		case proto.Size(full.Proto()) > maxStatusSize:
			detailsProblem = fmt.Sprintf("the status is %d bytes with them, over the limit of %d", proto.Size(full.Proto()), maxStatusSize)
		default:
			return full, "", nil
		}
	}

	coded, err := withInfo(nil)
	if err != nil {
		return plain, detailsProblem, err
	}
	return coded, detailsProblem, nil
}

// unsendable says why details failed to encode. A protobuf string must be
// valid UTF-8, which is the one way a map of strings can fail.
func unsendable(details map[string]string, err error) string {
	for k, v := range details {
		if !utf8.ValidString(k) || !utf8.ValidString(v) {
			return "not valid UTF-8"
		}
	}
	return err.Error()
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
// domainStatus; other errors are returned as-is.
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

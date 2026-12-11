package grpckit

import (
	"encoding/base64"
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

// maxTrailerSize bounds what a domain error's status takes of the response
// trailers: the status base64-encoded in grpc-status-details-bin plus the
// code percent-encoded in grpc-message. A peer or a proxy that limits
// headers to 8 KiB refuses more and the client gets a transport failure
// without the code. 6 KiB leaves room for the other trailers, the ones a
// handler sets included.
const maxTrailerSize = 6 * 1024

// trailerSize is what st takes of the trailers, as grpc-go writes them.
func trailerSize(st *status.Status) int {
	return base64.RawStdEncoding.EncodedLen(proto.Size(st.Proto())) + messageSize(st.Message())
}

// messageSize is the length of grpc-message for msg: grpc-go sends
// printable ASCII but '%' as it is and every other byte as %XX, an invalid
// byte as the three of U+FFFD.
func messageSize(msg string) int {
	n := 0
	for _, r := range msg {
		switch {
		case r >= ' ' && r <= '~' && r != '%':
			n++
		case r == utf8.RuneError:
			n += 9
		default:
			n += 3 * utf8.RuneLen(r)
		}
	}
	return n
}

// domainStatus is the status a domain error goes out as: an ErrorInfo
// detail carries its code and details. By the ddd convention the code is
// the error's Error(); text wrapped around it is not sent. grpcCode is
// never codes.OK (WithErrorCode refuses it).
//
// Details that cannot be sent are left out and detailsProblem says why.
// codeProblem says the code itself is in trouble: it cannot be encoded, so
// the client gets a plain status and cannot tell it is a domain error, or
// it is so long that the status may be refused even without details.
func domainStatus(code string, details map[string]string, grpcCode codes.Code) (st *status.Status, detailsProblem, codeProblem string) {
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
		case trailerSize(full) > maxTrailerSize:
			detailsProblem = fmt.Sprintf("the status takes %d bytes of trailers with them, over the limit of %d", trailerSize(full), maxTrailerSize)
		default:
			return full, "", ""
		}
	}

	coded, err := withInfo(nil)
	if err != nil {
		return plain, detailsProblem, fmt.Sprintf("the code cannot be encoded, the client gets a plain status: %v", err)
	}
	if size := trailerSize(coded); size > maxTrailerSize {
		codeProblem = fmt.Sprintf("the status takes %d bytes of trailers for the code alone, over the limit of %d: a peer may refuse it", size, maxTrailerSize)
	}
	return coded, detailsProblem, codeProblem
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

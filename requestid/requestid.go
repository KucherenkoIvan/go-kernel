// Package requestid carries an id of a request through a context, so that the
// log lines and the further calls that belong to one request can be found by it.
//
// The packages httpapi, grpckit, events, kafka and outbox of this module use it: an id
// that arrives with an HTTP request goes on with the gRPC calls and the messages
// that the request causes. With them, [From] is all that a service needs, for its
// own log lines. A transport of your own takes an id in with [WithIncoming] and
// passes it on under the name [Header].
//
// An id is for finding things. It proves nothing about who sent the request, and
// a client may send the same one twice.
//
// The functions keep no state, return no errors, and may be called from several
// goroutines. The module is at v0: a minor version may change this API.
package requestid

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"
)

// Header is the wire name of the request id in both HTTP headers and gRPC
// metadata.
const Header = "x-request-id"

type ctxKey struct{}

// With puts a request id into the context.
func With(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// From returns the request id from the context, or "" if there is none.
func From(ctx context.Context) string {
	id, _ := ctx.Value(ctxKey{}).(string)
	return id
}

// maxIncomingLen bounds an id accepted from outside the process.
const maxIncomingLen = 128

// WithIncoming puts an id received from outside the process (an HTTP header,
// gRPC metadata, a Kafka header) into the context. The id is copied into
// logs, headers and outbox rows on every later hop, so it is accepted only
// when it is 1 to 128 visible ASCII characters; otherwise a new id is
// generated, as Ensure does.
func WithIncoming(ctx context.Context, id string) context.Context {
	if !wellFormed(id) {
		return With(ctx, ddd.NewEntityID())
	}
	return With(ctx, id)
}

func wellFormed(id string) bool {
	if id == "" || len(id) > maxIncomingLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] <= ' ' || id[i] > '~' {
			return false
		}
	}
	return true
}

// Ensure returns a context that is guaranteed to carry a request id,
// generating one (UUIDv7) if absent.
func Ensure(ctx context.Context) context.Context {
	if From(ctx) != "" {
		return ctx
	}
	return With(ctx, ddd.NewEntityID())
}

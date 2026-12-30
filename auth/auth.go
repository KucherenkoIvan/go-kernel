// Package auth carries the caller's identity through a context, the same way for
// HTTP and gRPC.
//
// The middleware that checks a request's credentials puts a [Principal] into the
// context with [WithPrincipal], and the request's handler reads it with
// [PrincipalFrom]. The package checks no credentials: verifying a token or a
// session is the application's own work.
//
// Read the principal in the handler, and pass its fields to the business code as
// arguments: code that takes a user id says what it depends on, code that looks
// into a context doesn't. What a caller may do with a certain object is a
// business rule, and belongs there too. [Principal.HasRole] is for coarse checks
// at the door.
//
// The zero Principal is a caller without an id and roles. [PrincipalFrom]
// reports whether there is one at all, and that is the check to make. The
// functions may be called from several goroutines, as long as nobody changes
// the Roles of a principal that is in a context.
//
// The module is at v0: a minor version may change this API.
package auth

import "context"

// Principal is the authenticated caller.
type Principal struct {
	UserID string
	Roles  []string
}

// HasRole reports whether the principal has the given role.
func (p Principal) HasRole(role string) bool {
	for _, r := range p.Roles {
		if r == role {
			return true
		}
	}
	return false
}

type ctxKey struct{}

// WithPrincipal puts the authenticated principal into the context —
// called by authentication middleware after verifying credentials.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// PrincipalFrom returns the authenticated principal, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

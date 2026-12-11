package ddd

import (
	"errors"
	"maps"
)

// DomainError is an embeddable marker separating expected business errors
// from everything else. A domain error is part of a method's contract:
// transport layers map domain errors to response codes, while all other
// errors become 500 and go to error tracking.
//
//	type CouponExhaustedError struct{ ddd.DomainError }
//
//	func (e *CouponExhaustedError) Error() string { return "coupon_exhausted" }
//
// The marker method is unexported, so the only way to satisfy IsDomainError
// is to embed ddd.DomainError.
type DomainError struct{}

func (DomainError) isDomainError() {}

type domainErrorMarker interface {
	isDomainError()
}

// IsDomainError reports whether err (or any error in its chain) is an
// expected business error, i.e. a type embedding ddd.DomainError.
func IsDomainError(err error) bool {
	var m domainErrorMarker
	return errors.As(err, &m)
}

// DomainErrorCode returns the code of the domain error in err's chain: by
// convention a domain error's Error() is its code. Transports send this to
// clients instead of err.Error(), which for a wrapped domain error
// (fmt.Errorf("loading coupon: %w", err)) also carries the wrapping text.
// The outermost domain error in the chain wins.
func DomainErrorCode(err error) (code string, ok bool) {
	domainErr, ok := domainErrorIn(err)
	if !ok {
		return "", false
	}
	return domainErr.Error(), true
}

// DomainErrorDetails returns what the domain error in err's chain says
// about itself besides its code, or nil. A domain error has details when it
// has an ErrorDetails method:
//
//	type QuotaExceededError struct {
//		ddd.DomainError
//		Limit int
//	}
//
//	func (e *QuotaExceededError) Error() string { return "quota_exceeded" }
//
//	func (e *QuotaExceededError) ErrorDetails() map[string]string {
//		return map[string]string{"limit": strconv.Itoa(e.Limit)}
//	}
//
// Transports send the details to the client next to the code, so they are
// part of the method's contract like the code is: put there only what the
// client may read. The details are those of the same error DomainErrorCode
// takes the code from. The map returned is a copy.
//
// The method must have exactly this signature and be in the method set of
// the value returned as the error: one that returns a named map type, or
// has a pointer receiver on an error returned by value, is not found.
func DomainErrorDetails(err error) map[string]string {
	domainErr, ok := domainErrorIn(err)
	if !ok {
		return nil
	}
	detailed, ok := domainErr.(interface{ ErrorDetails() map[string]string })
	if !ok {
		return nil
	}
	details := detailed.ErrorDetails()
	if len(details) == 0 {
		return nil
	}
	return maps.Clone(details)
}

// domainErrorIn is the outermost domain error in err's chain.
func domainErrorIn(err error) (error, bool) {
	var m domainErrorMarker
	if !errors.As(err, &m) {
		return nil, false
	}
	domainErr, ok := m.(error)
	return domainErr, ok
}

package domain

import (
	"fmt"

	"github.com/KucherenkoIvan/go-kernel/ddd"
)

type AlreadyPaidError struct {
	ddd.DomainError
	ID string
}

func NewAlreadyPaidError(id string) error { return &AlreadyPaidError{ID: id} }

func (e *AlreadyPaidError) Error() string { return "paid already: " + e.ID }

type EmptyLineError struct {
	ddd.DomainError
	Line string
}

func (e *EmptyLineError) Error() string { return "empty: " + e.Line }

type NotFoundError struct{ ddd.DomainError }

func (e *NotFoundError) Error() string { return "no such order" }

type PaymentFailedError struct {
	ddd.DomainError
	Cause error
}

func (e *PaymentFailedError) Error() string { return "payment failed" }

// wrap keeps the marker of what it wraps.
func wrap(id string, err error) error { return fmt.Errorf("order %s: %w", id, err) }

package domain

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/requestid" // want domain-imports

	audit "example.com/broken/internal/features/audit/domain" // want feature-imports
)

const (
	TakenEventName = "stock.taken"
	EmptyEventName = "stock.empty"
)

var errPlain = errors.New("stock: a plain error") // want domain-error-plain

type EmptyError struct{ ddd.DomainError }

func (EmptyError) Error() string { return "empty" }

type PlainError struct{} // want domain-error-plain

func (PlainError) Error() string { return "plain" }

var ErrGone = &EmptyError{}

// NewGoneError does more than one thing.
func NewGoneError(name string) *EmptyError {
	if name == "" {
		return nil
	}
	return &EmptyError{}
}

func Refuse() error { return refuse() }

func refuse() error { return EmptyError{} }

// Shelf is an aggregate, by what it records.
type Shelf struct {
	ddd.EventRecorder[ddd.DomainEvent]
	id string
}

type stockState struct {
	shelf *Shelf
	boxes []*Box
	by    audit.Entry
	at    time.Time
}

// Box is an entity of the stock's.
type Box struct{ id, name string }

func (b *Box) Name() string { return b.name + b.id }

// Stock is an aggregate, by what is saved.
type Stock struct { // want aggregate-exported-state aggregate-holds-aggregate aggregate-holds-aggregate
	Left  int
	state stockState
}

func (s *Stock) Take() error {
	if s.Left == 0 {
		return errPlain
	}
	if s.Left < 0 {
		return fmt.Errorf("stock: %d left", s.Left) // want domain-error-plain
	}
	s.Left--
	s.state.shelf.Clear()
	s.state.at = time.Now() // want domain-clock
	return nil
}

func (s *Stock) Boxes() []*Box { return s.state.boxes }

func (s *Stock) Names() []string { return nil }

func (s *Stock) By() (audit.Entry, int) { return s.state.by, http.StatusOK }

func NewShelf() *Shelf { return &Shelf{id: ddd.NewEntityID() + requestid.Header} } // want domain-id

func NewTakenEvent() ddd.DomainEvent { return ddd.NewEvent(TakenEventName, 1) }

func (s *Shelf) Clear() { s.PushEvent(ddd.NewEvent(EmptyEventName, s.id)) } // want event-unhandled

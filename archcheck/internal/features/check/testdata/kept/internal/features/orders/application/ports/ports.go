package ports

import (
	"context"
	"errors"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"example.com/kept/internal/features/orders/domain"
)

type OrderRepository interface {
	Get(id string) (*domain.Order, error)
	Save(o *domain.Order) error
}

// ErrChanged is what Save says to a use-case that has to react.
var ErrChanged = errors.New("somebody else saved it first")

// NoteRepository saves what an aggregate gives out for that.
type NoteRepository interface{ Save(n domain.Note) error }

type OrderReadModel struct{ Of domain.Reference }

type ListReader interface {
	All() ([]OrderReadModel, error)
}

type ListWriter interface{ Put(id string) error }

type OrderEventProducer interface {
	Publish(ctx context.Context, tx ddd.Transaction, events ...domain.OrderEvent) error
}

type BuyerReader interface {
	Name(id string) (*string, error)
}

type MailGateway interface{ Mail(text string) error }

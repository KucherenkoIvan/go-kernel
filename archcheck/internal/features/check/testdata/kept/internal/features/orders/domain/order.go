package domain

import (
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"example.com/kept/internal/money"
	"example.com/kept/internal/shared/domain"
)

const (
	OrderPaidEventName    = "order.paid"
	OrderShippedEventName = "order.shipped"
)

// OrderEvent is what an order records.
type OrderEvent interface{ ddd.DomainEvent }

type OrderPaid struct{ ID string }

func NewOrderPaidEvent(id string) ddd.DomainEvent {
	return ddd.NewEvent(OrderPaidEventName, OrderPaid{id})
}

type orderState struct {
	id     string
	next   Reference
	lines  []*Line
	price  money.Amount
	to     domain.Country
	paidAt time.Time
}

type Order struct {
	ddd.EventRecorder[OrderEvent]
	state orderState
}

// NewOrder records an event that is made in place.
func NewOrder(id string) *Order {
	o := &Order{state: orderState{id: id}}
	o.PushEvent(ddd.NewEvent(OrderShippedEventName, o.state.next))
	return o
}

func (o *Order) Buyer() string { return o.state.id }

func (o *Order) Pay(at time.Time) error {
	if !o.state.paidAt.IsZero() {
		return NewAlreadyPaidError(o.state.id)
	}
	for _, l := range o.state.lines {
		if err := l.check(); err != nil {
			return wrap(o.state.id, err)
		}
	}
	o.state.paidAt = at
	o.PushEvent(NewOrderPaidEvent(o.state.id))
	return nil
}

func (o *Order) Ship() { o.PushEvent(ddd.NewEvent(OrderShippedEventName, o.state.next)) }

func (o *Order) Free() bool { return o.state.price.Zero() }

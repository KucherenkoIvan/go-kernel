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
	ddd.EventRecorder[ddd.DomainEvent]
	state orderState
}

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

package payorder

import (
	"context"
	"errors"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"example.com/kept/internal/features/orders/application/ports"
	"example.com/kept/internal/features/orders/domain"
)

type PayCommand struct {
	orders ports.OrderRepository
	events ports.OrderEventProducer
	clock  ddd.Clock
	buyers ports.BuyerReader
}

func NewPayCommand(orders ports.OrderRepository, events ports.OrderEventProducer, clock ddd.Clock, buyers ports.BuyerReader) *PayCommand {
	return &PayCommand{orders, events, clock, buyers}
}

// Execute makes errors of the domain for what its ports answer.
func (c *PayCommand) Execute(ctx context.Context, id string) error {
	order, err := c.orders.Get(id)
	if err != nil {
		return &domain.PaymentFailedError{Cause: err}
	}
	if order == nil {
		return &domain.NotFoundError{}
	}
	buyer, err := c.buyers.Name(order.Buyer())
	if err != nil {
		return err
	}
	if buyer == nil {
		return &domain.NotFoundError{}
	}
	if err := order.Pay(c.clock.Now()); err != nil {
		return err
	}
	if !order.Free() {
		if err := c.orders.Save(order); errors.Is(err, ports.ErrChanged) {
			return &domain.PaymentFailedError{Cause: err}
		}
	}
	return c.events.Publish(ctx, ddd.NoTransaction, order.PopEvents()...)
}

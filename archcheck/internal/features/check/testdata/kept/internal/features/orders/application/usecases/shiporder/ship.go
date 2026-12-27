package shiporder

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"example.com/kept/internal/features/orders/application/ports"
	"example.com/kept/internal/features/orders/domain"
)

type ShipCommand struct{ orders ports.OrderRepository }

func NewShipCommand(orders ports.OrderRepository) *ShipCommand { return &ShipCommand{orders} }

func (c *ShipCommand) Execute(id string) error { return change(c.orders, id, (*domain.Order).Ship) }

// change is what commands share.
func change(orders ports.OrderRepository, id string, by func(*domain.Order)) error {
	order, err := orders.Get(id)
	if err != nil {
		return err
	}
	by(order)
	return orders.Save(order)
}

// String is no use of it.
func (c *ShipCommand) String() string { return "ship" }

func (p *ShipPolicy) String() string { return "ship when paid" }

type ShipPolicy struct{ ship *ShipCommand }

func NewShipPolicy(ship *ShipCommand) *ShipPolicy { return &ShipPolicy{ship} }

func (p *ShipPolicy) Handle(_ context.Context, e ddd.DomainEvent) error {
	return p.ship.Execute(e.(ddd.Event[domain.OrderPaid]).Data.ID)
}

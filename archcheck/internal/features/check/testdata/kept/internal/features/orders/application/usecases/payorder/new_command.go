package payorder

import (
	"example.com/kept/internal/features/orders/application/ports"
	"example.com/kept/internal/features/orders/domain"
)

type NewCommand struct{ orders ports.OrderRepository }

func NewNewCommand(orders ports.OrderRepository) *NewCommand { return &NewCommand{orders} }

func (c *NewCommand) Execute(id string) error { return c.orders.Save(domain.NewOrder(id)) }

// TellCommand has no aggregate, but asks another service for something.
type TellCommand struct{ mail ports.MailGateway }

func (c *TellCommand) Execute() error { return c.mail.Mail("paid") }

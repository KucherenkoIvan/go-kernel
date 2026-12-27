package storage

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/events"

	"example.com/kept/internal/features/orders/domain"
)

type Publisher struct{ To *events.ChannelPublisher }

func (p Publisher) Publish(ctx context.Context, tx ddd.Transaction, all ...domain.OrderEvent) error {
	for _, e := range all {
		if err := p.To.Publish(ctx, tx, e); err != nil {
			return err
		}
	}
	return nil
}

type Buyers struct{}

func (Buyers) Name(id string) (*string, error) { return &id, nil }

package ports

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"example.com/broken/internal/features/stock/adapters/disk" // want application-imports
	"example.com/broken/internal/features/stock/domain"
)

type StockRepository interface {
	Get() (*domain.Stock, error)
	Save(s *domain.Stock) error
}

type StockEventProducer interface {
	Publish(ctx context.Context, tx ddd.Transaction, events ...ddd.DomainEvent) error
}

// Disk speaks of its adapter's own type.
type Disk interface{ Room() disk.Room }

package files

import (
	"os"

	"example.com/broken/internal/features/stock/domain"
)

type Stocks struct{}

func (s *Stocks) Get() (*domain.Stock, error) {
	if _, err := os.Stat("stock.json"); err != nil {
		return nil, domain.EmptyError{} // want domain-error-in-adapter
	}
	if len(os.Args) > 1 {
		return nil, domain.Refuse() // want domain-error-in-adapter
	}
	return &domain.Stock{}, nil
}

func (s *Stocks) Save(*domain.Stock) error { return nil }

func (s *Stocks) Sync() error { return nil }

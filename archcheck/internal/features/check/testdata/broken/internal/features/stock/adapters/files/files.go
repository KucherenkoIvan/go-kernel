package files

import (
	"errors"
	"os"

	"example.com/broken/internal/features/stock/domain"
)

type Stocks struct{}

func Open() (*Stocks, error) { return &Stocks{}, nil }

func (s *Stocks) Get() (*domain.Stock, error) {
	if _, err := os.Stat("stock.json"); err != nil {
		return nil, domain.EmptyError{} // want domain-error-in-adapter
	}
	if len(os.Args) > 1 {
		return nil, domain.Refuse() // want domain-error-in-adapter
	}
	if len(os.Args) > 2 {
		return nil, domain.ErrGone // want domain-error-in-adapter
	}
	if len(os.Args) > 3 {
		return nil, domain.NewGoneError("x") // want domain-error-in-adapter
	}
	if len(os.Args) > 4 {
		return nil, errors.Join(domain.ErrGone, os.ErrClosed) // want domain-error-in-adapter
	}
	return &domain.Stock{}, nil
}

func (s *Stocks) Save(*domain.Stock) error { return nil }

func (s *Stocks) Sync() error { return nil }

// Asks only compares.
func Asks(err error) bool { return err == domain.ErrGone || errors.Is(err, domain.ErrGone) }

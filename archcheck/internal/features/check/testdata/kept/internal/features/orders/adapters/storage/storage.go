package storage

import (
	"fmt"
	"os"

	"example.com/kept/internal/features/orders/application/ports"
	"example.com/kept/internal/features/orders/domain"
)

// LockedError is the adapter's own.
type LockedError struct{ File string }

func (e LockedError) Error() string { return e.File + " is locked" }

type Orders struct {
	file string
	rows map[string]*domain.Order
}

func NewOrders(file string) *Orders { return &Orders{file: file} }

func (o *Orders) Get(id string) (*domain.Order, error) { return o.rows[id], nil }

func (o *Orders) Save(*domain.Order) error {
	if _, err := os.Stat(o.file + ".lock"); err == nil {
		return LockedError{o.file}
	}
	if len(o.rows) > 1 {
		return ports.ErrChanged
	}
	if err := os.WriteFile(o.file, nil, 0o600); err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	return nil
}

type List struct{ rows []ports.OrderReadModel }

func (l *List) All() ([]ports.OrderReadModel, error) { return l.rows, nil }

func (l *List) Put(id string) error {
	l.rows = append(l.rows, ports.OrderReadModel{Of: domain.Reference{ID: id}})
	return nil
}

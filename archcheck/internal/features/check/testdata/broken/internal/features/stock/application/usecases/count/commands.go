package count

import (
	"context"
	"os"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"example.com/broken/internal/features/stock/adapters/disk" // want application-imports
	"example.com/broken/internal/features/stock/application/ports"
	"example.com/broken/internal/features/stock/domain"
)

type MissingError struct{ ddd.DomainError } // want domain-error-elsewhere

func (MissingError) Error() string { return "missing" }

type Syncer interface{ Sync() error } // want port-elsewhere

type TakeCommand struct {
	stocks ports.StockRepository
	events ports.StockEventProducer
}

func NewTakeCommand(stocks ports.StockRepository, events ports.StockEventProducer) *TakeCommand {
	return &TakeCommand{stocks, events}
}

func (c *TakeCommand) Execute(ctx context.Context) error {
	s, err := c.stocks.Get()
	if err != nil {
		return err
	}
	if s.Left == 0 {
		return domain.EmptyError{} // want invariant-outside-domain
	}
	switch s.Left {
	case 2:
		return domain.EmptyError{} // want invariant-outside-domain
	}
	switch of := s.Left; of {
	case 3:
		return domain.ErrGone // want invariant-outside-domain
	}
	for _, of := range s.Names() {
		if of == "" {
			return domain.EmptyError{} // want invariant-outside-domain
		}
	}
	var few = s.Left < 5
	if few {
		return domain.EmptyError{} // want invariant-outside-domain
	}
	left := s.Left
	switch {
	case left == 1:
		return domain.Refuse() // want invariant-outside-domain
	case ctx.Err() != nil:
		return domain.Refuse()
	}
	for _, b := range s.Boxes() {
		if b.Name() == "" {
			return domain.EmptyError{} // want invariant-outside-domain
		}
	}
	if err := s.Take(); err != nil {
		return err
	}
	if err := c.stocks.Save(s); err != nil {
		return err
	}
	return c.events.Publish(ctx, ddd.NoTransaction, domain.NewTakenEvent()) // want event-not-recorded
}

// CheckCommand works with ports alone, and makes one itself.
type CheckCommand struct{ disk ports.Disk }

func (c *CheckCommand) Execute() error { // want command-without-aggregate
	c.disk = &disk.Disk{}
	if _, err := os.ReadFile("count.txt"); err != nil { // want logic-reaches-host
		return MissingError{}
	}
	return nil
}

// Recheck isn't called Execute, but does something all the same.
func (c *CheckCommand) Recheck() int { return int(c.disk.Room()) } // want command-without-aggregate

type Recounter struct{ sync Syncer } // want use-case-without-kind

func NewRecounter(sync Syncer) *Recounter { return &Recounter{sync} }

func (r *Recounter) Execute() error { return r.sync.Sync() }

func Recount(stocks ports.StockRepository) error { // want use-case-without-kind
	_, err := stocks.Get()
	return err
}

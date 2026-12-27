package count

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"example.com/broken/internal/features/stock/application/ports"
)

type IdlePolicy struct{ seen int }

func NewIdlePolicy() *IdlePolicy { return &IdlePolicy{} }

func (p *IdlePolicy) Handle(context.Context, ddd.DomainEvent) error { // want policy-without-command
	p.seen++
	return nil
}

type StrayPolicy struct{ take *TakeCommand }

func (p *StrayPolicy) Handle(ctx context.Context) error { return p.take.Execute(ctx) } // want reaction-without-event

type LeftProjector struct{ take *TakeCommand }

func NewLeftProjector(take *TakeCommand) *LeftProjector { return &LeftProjector{take} }

func (p *LeftProjector) Handle(ctx context.Context, _ ddd.DomainEvent) error {
	return p.take.Execute(ctx) // want projector-beyond-read-models
}

type StockProjector struct{ stocks ports.StockRepository }

func (p *StockProjector) Handle(context.Context, ddd.DomainEvent) error {
	_, err := p.stocks.Get() // want projector-beyond-read-models
	return err
}

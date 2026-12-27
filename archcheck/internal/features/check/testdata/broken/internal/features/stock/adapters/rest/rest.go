package rest

import (
	"context"

	"example.com/broken/internal/features/stock/adapters/files" // want adapter-imports
	"example.com/broken/internal/features/stock/application/ports"
	"example.com/broken/internal/features/stock/application/usecases/count"
)

type checks interface{ Execute() error }

var _ checks = (*count.CheckCommand)(nil)

type Handlers struct {
	take    *count.TakeCommand
	left    *count.LeftQuery
	recount *count.Recounter
	stocks  ports.StockRepository
}

func New(take *count.TakeCommand, left *count.LeftQuery, recount *count.Recounter, stocks ports.StockRepository) *Handlers {
	return &Handlers{take, left, recount, stocks}
}

func (h *Handlers) Take() error { return h.take.Execute(context.Background()) }

func (h *Handlers) Raw() error {
	_, err := h.stocks.Get() // want entry-past-use-cases
	return err
}

func (h *Handlers) Reset() {
	h.stocks = &files.Stocks{} // want port-bound-outside-root
}

func (h *Handlers) Open() error {
	var err error
	h.stocks, err = files.Open() // want port-bound-outside-root
	return err
}

func (h *Handlers) Let() error {
	_, err := h.stocks.Get() //archcheck:ignore entry-past-use-cases one place is let through
	if err != nil {
		return err
	}
	//archcheck:ignore entry-past-use-cases so is the line after a comment
	_, err = h.stocks.Get()
	//archcheck:ignore port-bound-outside-root nothing is bound here, want exception-unneeded
	_, err = h.stocks.Get() // want entry-past-use-cases
	return err
}

package rest

import (
	"context"
	"errors"
	"fmt"

	"example.com/kept/internal/features/orders/application/usecases/payorder"
	"example.com/kept/internal/features/orders/application/usecases/vieworders"
	"example.com/kept/internal/features/orders/domain"
	"example.com/kept/internal/shared/infra/web"
)

type Handlers struct {
	pay  *payorder.PayCommand
	list *vieworders.ListQuery
}

func New(pay *payorder.PayCommand, list *vieworders.ListQuery) *Handlers { return &Handlers{pay, list} }

func (h *Handlers) RegisterRoutes(r *web.Router) {
	r.Handle("POST /orders/{id}/pay", h.pays)
	r.Handle("GET /orders", h.lists)
	r.Handle("GET /help", h.help)
}

func (h *Handlers) pays(id string) error {
	err := h.pay.Execute(context.Background(), id)
	var paid *domain.AlreadyPaidError
	if errors.As(err, &paid) || errors.Is(err, &domain.NotFoundError{}) { // it compares, and makes none
		return fmt.Errorf("pay: %w", err)
	}
	return err
}

func (h *Handlers) lists(string) error {
	_, err := h.list.Execute()
	return err
}

// help has nothing to ask a use-case.
func (h *Handlers) help(string) error { return nil }

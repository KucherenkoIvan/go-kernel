package rest

import "example.com/kept/internal/billing/application/usecases/viewtotal"

type Handler struct{ total *viewtotal.TotalQuery }

func New(total *viewtotal.TotalQuery) *Handler { return &Handler{total} }

func (h *Handler) Total(string) error {
	_, err := h.total.Execute()
	return err
}

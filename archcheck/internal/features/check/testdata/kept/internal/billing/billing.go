// Package billing is a feature: it holds an application.
package billing

import (
	"example.com/kept/internal/billing/adapters/rest"
	"example.com/kept/internal/billing/adapters/totals"
	"example.com/kept/internal/billing/application/usecases/viewtotal"
	"example.com/kept/internal/shared/infra/web"
)

type Billing struct{ handler *rest.Handler }

func New() *Billing {
	return &Billing{rest.New(viewtotal.NewTotalQuery(totals.Totals{}))}
}

func (b *Billing) RegisterRoutes(r *web.Router) { r.Handle("GET /total", b.handler.Total) }

package vieworders

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"example.com/kept/internal/features/orders/application/ports"
	"example.com/kept/internal/features/orders/domain"
)

type ListQuery struct{ list ports.ListReader }

func NewListQuery(list ports.ListReader) *ListQuery { return &ListQuery{list} }

// Execute works with a value of the domain.
func (q *ListQuery) Execute() ([]string, error) {
	all, err := q.list.All()
	var short []string
	for _, o := range all {
		short = append(short, o.Of.Short())
	}
	return short, err
}

type ListProjector struct{ list ports.ListWriter }

func NewListProjector(list ports.ListWriter) *ListProjector { return &ListProjector{list} }

func (p *ListProjector) Handle(_ context.Context, e ddd.DomainEvent) error {
	return p.list.Put(e.(ddd.Event[domain.OrderPaid]).Data.ID)
}

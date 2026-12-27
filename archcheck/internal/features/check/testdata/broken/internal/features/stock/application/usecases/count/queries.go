package count

import (
	"example.com/broken/internal/features/stock/application/ports"
	"example.com/broken/internal/features/stock/domain"
)

type LeftQuery struct{ stocks ports.StockRepository }

func NewLeftQuery(stocks ports.StockRepository) *LeftQuery { return &LeftQuery{stocks} }

func (q *LeftQuery) Execute() (int, error) {
	s, err := q.stocks.Get() // want query-uses-aggregate
	if err != nil {
		return 0, err
	}
	return s.Left, q.save(s) // the method in between is no use-case of its own
}

func (q *LeftQuery) save(s *domain.Stock) error {
	return q.stocks.Save(s) // want query-changes-state
}

func (q *LeftQuery) Names(boxes []*domain.Box) []string {
	var names []string
	for _, b := range boxes {
		names = append(names, b.Name()) // want query-uses-aggregate
	}
	return names
}

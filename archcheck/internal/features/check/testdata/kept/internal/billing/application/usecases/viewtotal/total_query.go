package viewtotal

import "example.com/kept/internal/billing/application/ports"

type TotalQuery struct{ totals ports.TotalReader }

func NewTotalQuery(totals ports.TotalReader) *TotalQuery { return &TotalQuery{totals} }

func (q *TotalQuery) Execute() (int, error) { return q.totals.Total() }

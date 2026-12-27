// Package checkcode looks where a repository leaves the kernel's architecture.
package checkcode

import (
	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/application/ports"
	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/domain"
)

type CheckQuery struct{ code ports.CodeReader }

func NewCheckQuery(code ports.CodeReader) *CheckQuery { return &CheckQuery{code} }

func (q *CheckQuery) Execute(dir string) ([]domain.Finding, error) {
	code, err := q.code.Read(dir)
	if err != nil {
		return nil, err
	}
	return domain.Check(code), nil
}

// Package checkcode looks where a repository leaves the kernel's architecture.
package checkcode

import (
	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/application/ports"
	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/domain"
)

type CheckQuery struct {
	code       ports.CodeReader
	exceptions ports.ExceptionsReader
}

func NewCheckQuery(code ports.CodeReader, exceptions ports.ExceptionsReader) *CheckQuery {
	return &CheckQuery{code, exceptions}
}

func (q *CheckQuery) Execute(dir string) ([]domain.Finding, error) {
	exceptions, err := q.exceptions.Read(dir)
	if err != nil {
		return nil, err
	}
	code, err := q.code.Read(dir)
	if err != nil {
		return nil, err
	}
	return domain.Check(code, exceptions), nil
}

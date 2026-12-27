// Package ports says what the check needs from outside.
package ports

import "github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/domain"

// CodeReader reads the module in a folder.
type CodeReader interface {
	Read(dir string) (domain.Code, error)
}

// ExceptionsReader reads what a repository accepts. None are no error.
type ExceptionsReader interface {
	Read(dir string) ([]domain.Exception, error)
}

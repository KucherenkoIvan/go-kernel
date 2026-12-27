// Package check looks where code leaves the kernel's architecture.
package check

import (
	"io"

	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/adapters/cli"
	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/adapters/exceptions"
	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/adapters/gocode"
	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/application/usecases/checkcode"
)

type Feature struct{ CLI *cli.Command }

// New takes where to say that a system is left out.
func New(notes io.Writer) *Feature {
	return &Feature{CLI: cli.New(checkcode.NewCheckQuery(gocode.NewReader(notes), exceptions.File{}))}
}

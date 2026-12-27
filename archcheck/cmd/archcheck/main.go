// archcheck prints where the Go code of a module leaves the kernel's
// architecture, and exits with 1 if it does. Run it where go.mod is.
package main

import (
	"os"

	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check"
)

func main() {
	os.Exit(check.New(os.Stderr).CLI.Run(".", os.Args[1:], os.Stdout, os.Stderr))
}

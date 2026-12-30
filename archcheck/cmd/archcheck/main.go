// Archcheck prints where the Go code of a service leaves a layered
// architecture: business rules in a domain package, use cases around it, and
// adapters for databases, servers and other programs on the outside.
//
// Usage, in the folder of the service's go.mod:
//
//	archcheck
//	archcheck -why <rule>
//
// The first prints a line for each place, with the file, the line, the name of
// the rule and what is wrong. The second prints the sentence behind a rule and
// the address of the page that it is from.
//
// It exits with 0 when it finds nothing, 1 after findings and 2 when it can't
// check. It reads the types of the code for Linux, macOS and Windows, and
// leaves out tests and generated files. It changes nothing.
//
// A comment above the line, or above the package clause, makes an exception,
// and has to give a reason:
//
//	//archcheck:ignore domain-imports its amounts are what we count in
//
// The rules expect the folders cmd, and domain, application and adapters in
// each feature, so it is of use only to a service that has them. The module is
// at v0: a minor version may add rules.
package main

import (
	"os"

	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check"
)

func main() {
	os.Exit(check.New(os.Stderr).CLI.Run(".", os.Args[1:], os.Stdout, os.Stderr))
}

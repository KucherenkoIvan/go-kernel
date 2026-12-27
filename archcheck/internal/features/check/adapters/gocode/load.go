// Package gocode reads Go code with the compiler's own types.
package gocode

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"golang.org/x/tools/go/packages"

	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/domain"
)

var systems = []string{"linux", "darwin", "windows"}

type Reader struct{ notes io.Writer }

func NewReader(notes io.Writer) *Reader { return &Reader{notes} }

// Read takes the code of all systems. One that the module isn't built for is
// left out with a note, unless it is this one.
func (r *Reader) Read(dir string) (domain.Code, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return domain.Code{}, err
	}
	loads := make([]load, len(systems))
	var all sync.WaitGroup
	for i, system := range systems {
		all.Go(func() { loads[i] = loadFor(dir, system) })
	}
	all.Wait()
	c := collector{dir: dir, files: map[string]bool{}, byPath: map[string]*domain.Package{}}
	for i, l := range loads {
		if l.err != nil && systems[i] == runtime.GOOS {
			return domain.Code{}, l.err
		}
		if l.err != nil {
			_, _ = fmt.Fprintf(r.notes, "archcheck: without %s: %v\n", systems[i], l.err)
			continue
		}
		c.add(l)
	}
	slices.SortFunc(c.code.Packages, func(a, b *domain.Package) int { return strings.Compare(a.Path, b.Path) })
	if !slices.ContainsFunc(c.code.Packages, func(p *domain.Package) bool { return p.Program }) {
		return domain.Code{}, errors.New("no program here")
	}
	return c.code, nil
}

type load struct {
	fset     *token.FileSet
	packages []*packages.Package
	err      error
}

func loadFor(dir, system string) load {
	l := load{fset: token.NewFileSet()}
	l.packages, l.err = packages.Load(&packages.Config{
		Dir: dir, Fset: l.fset, Env: append(os.Environ(), "GOOS="+system, "CGO_ENABLED=0"),
		// Export data spares it the source of everything that is imported.
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedImports | packages.NeedModule |
			packages.NeedTypes | packages.NeedTypesInfo | packages.NeedSyntax | packages.NeedExportFile,
	}, "./...")
	for _, p := range l.packages {
		if len(p.Errors) > 0 && l.err == nil {
			l.err = p.Errors[0]
		}
	}
	return l
}

// collector joins the systems: a file says the same on each that has it.
type collector struct {
	dir    string
	files  map[string]bool
	code   domain.Code
	byPath map[string]*domain.Package
}

func (c *collector) add(l load) {
	for _, p := range l.packages {
		if p.Module != nil {
			c.code.Module = p.Module.Path
		}
	}
	for _, p := range l.packages {
		for _, file := range p.Syntax {
			name := l.fset.Position(file.Package).Filename
			if c.files[name] || ast.IsGenerated(file) {
				continue
			}
			c.files[name] = true
			f := reading{collector: c, fset: l.fset, info: p.TypesInfo, into: c.packageOf(p)}
			f.file(file)
		}
	}
}

func (c *collector) own(path string) bool {
	return path == c.code.Module || strings.HasPrefix(path, c.code.Module+"/")
}

func (c *collector) packageOf(p *packages.Package) *domain.Package {
	into := c.byPath[p.PkgPath]
	if into == nil {
		into = &domain.Package{Path: p.PkgPath, Program: p.Name == "main"}
		c.byPath[p.PkgPath] = into
		c.code.Packages = append(c.code.Packages, into)
	}
	return into
}

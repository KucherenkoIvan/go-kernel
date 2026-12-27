// Package exceptions reads the file in which a repository lists what it accepts.
package exceptions

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/domain"
)

// Name is the file's, in the repository's root.
const Name = ".archcheck"

type File struct{}

// Read takes a line as "<what> <where>: <reason>".
func (File) Read(dir string) ([]domain.Exception, error) {
	text, err := os.ReadFile(filepath.Join(dir, Name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []domain.Exception
	for i, line := range strings.Split(string(text), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rest, reason, _ := strings.Cut(line, ": ")
		what, where, _ := strings.Cut(rest, " ")
		where = strings.TrimSpace(where)
		if where == "" || strings.TrimSpace(reason) == "" {
			return nil, fmt.Errorf("%s:%d: a line is \"<what> <where>: <reason>\"", Name, i+1)
		}
		all = append(all, domain.Exception{What: what, Where: where, At: domain.Place{File: Name, Line: i + 1}})
	}
	return all, nil
}

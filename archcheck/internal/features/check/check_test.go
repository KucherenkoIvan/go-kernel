package check_test

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check"
	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/adapters/gocode"
	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/domain"
)

func run(t *testing.T, dir string, args ...string) (findings []string, code int) {
	t.Helper()
	var out, errs bytes.Buffer
	code = check.New(&errs).CLI.Run(dir, args, &out, &errs)
	if errs.Len() > 0 {
		t.Fatal(errs.String())
	}
	place := regexp.MustCompile(`^[^:]+:\d+: [a-z-]+`)
	for line := range strings.Lines(out.String()) {
		findings = append(findings, place.FindString(line))
	}
	return findings, code
}

// wanted reads "want <rule> ..." at the end of a line.
func wanted(t *testing.T, dir string) []string {
	t.Helper()
	marks := regexp.MustCompile(`\bwant((?: [a-z]+(?:-[a-z]+)+)+)$`)
	var all []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		text, err := os.ReadFile(path)
		name, _ := filepath.Rel(dir, path)
		for i, line := range strings.Split(string(text), "\n") {
			if m := marks.FindStringSubmatch(line); m != nil {
				for _, rule := range strings.Fields(m[1]) {
					all = append(all, fmt.Sprintf("%s:%d: %s", filepath.ToSlash(name), i+1, rule))
				}
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestBrokenService(t *testing.T) {
	got, code := run(t, "testdata/broken")
	want := wanted(t, "testdata/broken")
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("missed %s", w)
		}
	}
	for _, g := range got {
		if !slices.Contains(want, g) {
			t.Errorf("wrong %s", g)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d findings, want %d", len(got), len(want))
	}
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	for _, r := range domain.Rules {
		if !slices.ContainsFunc(want, func(w string) bool { return strings.HasSuffix(w, " "+r.Name) }) {
			t.Errorf("nothing breaks %s", r.Name)
		}
	}
}

// The checker is held to the rules itself, without an exception.
func TestKeptServices(t *testing.T) {
	for _, dir := range []string{"testdata/kept", "../../.."} {
		if got, code := run(t, dir); len(got) > 0 || code != 0 {
			t.Errorf("%s: exit code %d, findings %q", dir, code, got)
		}
	}
	code, err := gocode.NewReader(io.Discard).Read("../../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range code.Packages {
		if len(p.Exceptions) > 0 {
			t.Errorf("the checker has the exceptions %v", p.Exceptions)
		}
	}
}

func TestRulesQuoteTheDocs(t *testing.T) {
	for _, r := range domain.Rules {
		page, err := os.ReadFile("../../../../" + r.Page)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), r.Sentence) {
			t.Errorf("%s: %s doesn't say %q", r.Name, r.Page, r.Sentence)
		}
	}
}

// service is a module with one program in it.
func service(t *testing.T, path, main string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cmd"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"go.mod": "module example.com/tiny\n\ngo 1.26.0\n", path: main} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestExceptionNeedsAReason(t *testing.T) {
	for path, main := range map[string]string{
		"cmd/main.go": "package main\n\n//archcheck:ignore domain-clock\nfunc main() {}\n",
		"main.go":     "package main\n\n//archcheck:ignore domain-clock\nfunc main() {}\n",
		"cmd/tiny.go": "// Tiny does nothing.\n//\n//archcheck:ports-only\npackage main\n\nfunc main() {}\n",
	} {
		got, _ := run(t, service(t, path, main))
		if want := []string{path + ":3: exception-unneeded"}; !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// None of these may look like code that keeps to the model.
func TestCannotCheck(t *testing.T) {
	const main = "package main\n\nfunc main() {}\n"
	for name, c := range map[string]struct {
		dir  string
		args []string
	}{
		"code that doesn't compile":       {service(t, "cmd/main.go", "package main\n\nfunc main() { no() }\n"), nil},
		"no program":                      {service(t, "cmd/main.go", "package lib\n"), nil},
		"no module":                       {t.TempDir(), nil},
		"an argument":                     {service(t, "cmd/main.go", main), []string{"./..."}},
		"a flag that doesn't exist":       {service(t, "cmd/main.go", main), []string{"-fast"}},
		"the reason of a rule we haven't": {service(t, "cmd/main.go", main), []string{"-why", "taste"}},
	} {
		t.Run(name, func(t *testing.T) {
			var out, errs bytes.Buffer
			if code := check.New(&errs).CLI.Run(c.dir, c.args, &out, &errs); code != 2 || out.Len() > 0 || errs.Len() == 0 {
				t.Errorf("exit code %d, out %q, errors %q", code, out.String(), errs.String())
			}
		})
	}
}

func TestWhy(t *testing.T) {
	for _, r := range domain.Rules {
		var out, errs bytes.Buffer
		if code := check.New(&errs).CLI.Run(".", []string{"-why", r.Name}, &out, &errs); code != 0 || !strings.Contains(out.String(), r.Sentence) || !strings.Contains(out.String(), r.Page) {
			t.Errorf("%s: exit code %d, %q", r.Name, code, out.String())
		}
	}
}

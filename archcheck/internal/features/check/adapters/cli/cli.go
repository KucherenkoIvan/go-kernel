// Package cli is the check as a command: a line for each finding.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/application/usecases/checkcode"
	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/domain"
)

const (
	clean  = 0
	broken = 1
	failed = 2
)

type Command struct{ check *checkcode.CheckQuery }

func New(check *checkcode.CheckQuery) *Command { return &Command{check} }

// Run checks the module in dir and returns the exit code.
func (c *Command) Run(dir string, args []string, out, errs io.Writer) int {
	flags := flag.NewFlagSet("archcheck", flag.ContinueOnError)
	flags.SetOutput(errs)
	why := flags.String("why", "", "print the sentence of go-kernel's docs that `rule` comes from")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return clean
	} else if err != nil {
		return failed
	}
	if flags.NArg() > 0 {
		say(errs, "archcheck takes no arguments: run it where go.mod is\n")
		return failed
	}
	if *why != "" {
		return explain(*why, out, errs)
	}
	findings, err := c.check.Execute(dir)
	if err != nil {
		say(errs, "archcheck: %v\n", err)
		return failed
	}
	for _, f := range findings {
		say(out, "%s:%d: %s: %s\n", f.At.File, f.At.Line, f.Rule, f.Text)
	}
	if len(findings) > 0 {
		return broken
	}
	return clean
}

func explain(name string, out, errs io.Writer) int {
	for _, r := range domain.Rules {
		if r.Name == name {
			say(out, "%s\n\nhttps://%s/blob/master/docs/architecture/%s\n", r.Sentence, domain.Kernel, r.Page)
			return clean
		}
	}
	say(errs, "archcheck: no rule %s; there are:\n", name)
	for _, r := range domain.Rules {
		say(errs, "  %s\n", r.Name)
	}
	return failed
}

// say has nobody to tell when the terminal is gone.
func say(to io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(to, format, args...) }

package domain

import (
	"cmp"
	"slices"
)

// Ignore accepts what one rule finds: in a line, or in a package and what is
// under it.
const Ignore = "ignore"

// These are only about packages.
const (
	// portsOnly packages, with what is under them, are outside the layers on
	// purpose: only the rules about ports and adapters hold there.
	portsOnly = "ports-only"
	// domainMayImport is about one package, and nothing under it.
	domainMayImport = "domain-may-import"
)

// exempt is the nearest exception that takes a package out of the layers.
func (m *model) exempt(path string) (Exception, bool) {
	var best Exception
	for _, e := range m.exceptions {
		if e.Word == portsOnly && under(path, e.Package) && len(e.Package) > len(best.Package) {
			best = e
		}
	}
	return best, best.Package != ""
}

// allowed is the exception that lets the domain import a package.
func (m *model) allowed(path string) (Exception, bool) {
	i := slices.IndexFunc(m.exceptions, func(e Exception) bool { return e.Word == domainMayImport && e.Package == path })
	if i < 0 {
		return Exception{}, false
	}
	return m.exceptions[i], true
}

// remaining takes out the findings that are accepted, and adds the exceptions
// that are wrong or accept none.
func (m *model) remaining() []Finding {
	left := slices.DeleteFunc(m.findings, m.accepted)
	for _, e := range m.exceptions {
		if text := m.wrong(e); text != "" {
			left = append(left, Finding{Rule: unneeded, At: e.At, Text: text})
		}
	}
	slices.SortFunc(left, func(a, b Finding) int {
		return cmp.Or(cmp.Compare(a.At.File, b.At.File), cmp.Compare(a.At.Line, b.At.Line), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Text, b.Text))
	})
	return slices.Compact(left)
}

func (m *model) wrong(e Exception) string {
	switch {
	case e.Word != Ignore && e.Word != portsOnly && e.Word != domainMayImport:
		return "there is no archcheck:" + e.Word
	case e.Word != Ignore && e.Package == "":
		return e.Word + " belongs above a package clause"
	case e.Reason == "":
		return e.Word + " needs a reason"
	case m.needed[e]:
		return ""
	case e.Word == Ignore:
		return "nothing needs this ignore of " + e.Rule
	}
	return "nothing needs " + e.Word + " here"
}

func (m *model) accepted(f Finding) bool {
	yes := false
	for _, e := range m.exceptions {
		if e.Word != Ignore || e.Rule != f.Rule {
			continue
		}
		// One about a package outside the layers stops at them.
		stops := m.homes[e.Package].layer == exemptLayer && m.homes[f.pkg].layer != exemptLayer
		if e.At.File == f.At.File && e.Line == f.At.Line || under(f.pkg, e.Package) && !stops {
			m.needed[e], yes = true, true
		}
	}
	return yes
}

package domain

import (
	"cmp"
	"slices"
)

// Exception is a line of the repository's exceptions file, about a package and
// what is under it. What is the name of a rule that doesn't hold there, or one
// of the two below.
type Exception struct {
	What, Where string
	At          Place
}

const (
	// portsOnly packages are outside the layers on purpose: only the rules about
	// ports and adapters hold there.
	portsOnly = "ports-only"
	// domainMayImport is about one package, and nothing under it.
	domainMayImport = "domain-may-import"
)

// exempt is the nearest exception that takes a package out of the layers.
func (m *model) exempt(pkg string) (Exception, bool) {
	var best Exception
	for _, e := range m.exceptions {
		if e.What == portsOnly && under(pkg, e.Where) && len(e.Where) > len(best.Where) {
			best = e
		}
	}
	return best, best.Where != ""
}

// allowed is the exception that lets the domain import a package.
func (m *model) allowed(path string) (Exception, bool) {
	i := slices.IndexFunc(m.exceptions, func(e Exception) bool { return e.What == domainMayImport && e.Where == m.rel(path) })
	if i < 0 {
		return Exception{}, false
	}
	return m.exceptions[i], true
}

// remaining takes out the findings that are accepted, and adds what accepts
// none.
func (m *model) remaining() []Finding {
	left := slices.DeleteFunc(m.findings, m.accepted)
	for _, e := range m.exceptions {
		if !m.needed[e] {
			left = append(left, Finding{Rule: unneeded, At: e.At, Text: "nothing needs " + e.What + " " + e.Where})
		}
	}
	for _, p := range m.packages {
		for _, i := range p.Ignores {
			if i.Reason == "" {
				left = append(left, Finding{Rule: unneeded, At: i.At, Text: "an ignore is a rule and a reason"})
			} else if !m.silent[i] {
				left = append(left, Finding{Rule: unneeded, At: i.At, Text: "nothing needs this ignore of " + i.Rule})
			}
		}
	}
	slices.SortFunc(left, func(a, b Finding) int {
		return cmp.Or(cmp.Compare(a.At.File, b.At.File), cmp.Compare(a.At.Line, b.At.Line), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Text, b.Text))
	})
	return slices.Compact(left)
}

func (m *model) accepted(f Finding) bool {
	yes := false
	for _, e := range m.exceptions {
		// One about a package outside the layers stops at them.
		stops := m.homes[m.code.Module+"/"+e.Where].layer == exemptLayer && m.homes[f.pkg].layer != exemptLayer
		if e.What == f.Rule && under(m.rel(f.pkg), e.Where) && !stops {
			m.needed[e], yes = true, true
		}
	}
	for _, p := range m.packages {
		for _, i := range p.Ignores {
			if i.Rule == f.Rule && i.Reason != "" && i.At.File == f.At.File && i.Line == f.At.Line {
				m.silent[i], yes = true, true
			}
		}
	}
	return yes
}

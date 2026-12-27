package domain

import (
	"fmt"
	"go/token"
	"slices"
	"strings"
)

func (m *model) domainRules(p *Package, h home) {
	if h.layer == domainLayer {
		m.purity(p)
		for _, t := range p.Types {
			if m.aggregates[Symbol{p.Path, t.Name}] {
				m.aggregateRules(p, t)
			}
		}
		return
	}
	if h.layer.logic() {
		for _, t := range p.Types {
			if m.domainError(Symbol{p.Path, t.Name}) {
				m.finds(errorElsewhere, p, t.At, t.Name+" is a domain error, but not in the domain")
			}
		}
	}
	if h.layer < rootLayer {
		return
	}
	for _, f := range p.Funcs {
		for _, v := range f.Made {
			if m.makesDomainError(v.Of) {
				m.madeError(p, h, f, v)
			}
		}
		for _, u := range f.Uses {
			if m.makesEvent(u.Of) {
				m.finds(eventNotRecorded, p, u.At, f.Name+" makes an event itself, by "+m.name(u.Of))
			}
		}
	}
}

// madeError: an adapter has no domain errors to make. A use-case has, for what a
// port answered, but not for what the aggregate's own state says.
func (m *model) madeError(p *Package, h home, f Func, v Made) {
	if h.layer == adapterLayer || h.layer == infraLayer {
		m.finds(errorInAdapter, p, v.At, f.Name+" makes a domain error, by "+m.name(v.Of))
		return
	}
	if i := slices.IndexFunc(v.On, func(s Symbol) bool { return m.aggregates[s] || m.entities[s] }); i >= 0 {
		m.finds(invariantOutside, p, v.At, f.Name+" looks at the state of "+m.name(v.On[i])+" and makes a domain error")
	}
}

// makesDomainError is about a type, a function that may make one, or a variable
// that holds one.
func (m *model) makesDomainError(s Symbol) bool {
	for range len(m.funcs) { // one function after the other, and never in circles
		fs := m.funcs[s]
		if len(fs) == 0 {
			break
		}
		if strings.HasPrefix(s.Name, "New") && slices.ContainsFunc(fs[0].Results, m.domainError) {
			return true
		}
		s = fs[0].Makes
	}
	return m.domainError(s)
}

// makesEvent says whether a function is the kernel's constructor of events, or
// one of the domain's that returns what that made.
func (m *model) makesEvent(s Symbol) bool {
	if newEvent(s) {
		return true
	}
	return m.layerOf(s) == domainLayer && slices.ContainsFunc(m.funcs[s], func(f Func) bool {
		return slices.ContainsFunc(f.Results, m.event) && slices.ContainsFunc(f.Uses, func(u Use) bool { return newEvent(u.Of) })
	})
}

func newEvent(s Symbol) bool { return s == ddd("NewEvent") || s == ddd("NewEventAt") }

func (m *model) purity(p *Package) {
	for _, f := range p.Funcs {
		for _, u := range f.Uses {
			switch u.Of {
			case Symbol{"time", "Now"}, Symbol{"time", "Since"}, Symbol{"time", "Until"}:
				m.finds(domainClock, p, u.At, f.Name+" asks time."+u.Of.Name)
			case ddd("NewEntityID"), ddd("UUIDv7Generator.NewID"):
				m.finds(domainID, p, u.At, f.Name+" makes an id itself")
			case Symbol{"errors", "New"}:
				m.finds(plainError, p, u.At, f.Name+" makes an error without ddd.DomainError")
			case Symbol{"fmt", "Errorf"}: // one that wraps another has the marker of that one
				if !strings.Contains(u.Text, "%w") {
					m.finds(plainError, p, u.At, f.Name+" makes an error without ddd.DomainError")
				}
			}
			if u.Of.Package == "github.com/google/uuid" && strings.HasPrefix(u.Of.Name, "New") {
				m.finds(domainID, p, u.At, f.Name+" makes an id itself")
			}
		}
	}
	for _, t := range p.Types {
		s := Symbol{p.Path, t.Name}
		if !t.Interface && m.funcs[Symbol{p.Path, t.Name + ".Error"}] != nil && !m.domainError(s) {
			m.finds(plainError, p, t.At, t.Name+" is an error without ddd.DomainError")
		}
	}
}

const longest = 300 // lines of an aggregate

func (m *model) aggregateRules(p *Package, t Type) {
	lines := t.Lines
	for _, f := range methods(p, t.Name) {
		lines += f.Lines
	}
	if lines > longest {
		m.finds(tooLong, p, t.At, fmt.Sprintf("%s has %d lines", t.Name, lines))
	}
	var open []string
	for _, f := range t.Fields {
		if !f.Embedded && token.IsExported(f.Name) {
			open = append(open, f.Name)
		}
	}
	if len(open) > 0 {
		m.finds(exportedState, p, t.At, t.Name+" has the exported fields "+strings.Join(open, ", "))
	}
	for _, other := range m.held(Symbol{p.Path, t.Name}, map[Symbol]bool{}) {
		m.finds(holdsAggregate, p, t.At, t.Name+" holds the aggregate "+other.Name)
	}
}

// held are the aggregates in an aggregate's state, however deep.
func (m *model) held(in Symbol, seen map[Symbol]bool) []Symbol {
	var out []Symbol
	seen[in] = true
	for _, f := range m.types[in].Fields {
		for _, s := range f.Types {
			switch {
			case seen[s] || m.layerOf(s) != domainLayer:
			case m.aggregates[s]:
				seen[s] = true
				out = append(out, s)
			default:
				out = append(out, m.held(s, seen)...)
			}
		}
	}
	return out
}

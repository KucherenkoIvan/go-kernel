package domain

import (
	"maps"
	"slices"
	"strings"
)

// model is the code with everything the rules look up in it.
type model struct {
	code       Code
	exceptions []Exception
	needed     map[Exception]bool // those that accept something
	homes      map[string]home    // by import path
	packages   []*Package         // those that are held to the rules

	types      map[Symbol]Type
	funcs      map[Symbol][]Func // one for each system that has its own
	aggregates map[Symbol]bool
	entities   map[Symbol]bool
	bindings   []Binding
	adapters   map[Symbol]bool // the types bound to a port of another package

	findings []Finding
}

// Check says where the code leaves the model, except where an exception accepts it.
func Check(code Code) []Finding {
	m := &model{
		code: code, needed: map[Exception]bool{}, homes: map[string]home{},
		types: map[Symbol]Type{}, funcs: map[Symbol][]Func{}, aggregates: map[Symbol]bool{}, entities: map[Symbol]bool{}, adapters: map[Symbol]bool{},
	}
	for _, p := range code.Packages {
		m.exceptions = append(m.exceptions, p.Exceptions...)
	}
	m.settle()
	m.product()
	m.index()
	for _, p := range m.packages {
		h := m.homes[p.Path]
		m.structureRules(p, h)
		m.domainRules(p, h)
		m.applicationRules(p, h)
		m.adapterRules(p, h)
	}
	m.eventRules()
	return m.remaining()
}

func (m *model) index() {
	for _, p := range m.packages {
		for _, t := range p.Types {
			m.types[Symbol{p.Path, t.Name}] = t
		}
		for _, f := range p.Funcs {
			name := Symbol{p.Path, f.Name}
			m.funcs[name] = append(m.funcs[name], f)
			for _, b := range f.Bindings {
				if m.binds(b) {
					m.bindings = append(m.bindings, b)
					m.adapters[b.To] = true
				}
			}
		}
	}
	for _, p := range m.packages {
		m.findAggregates(p)
	}
	for a := range m.aggregates {
		m.findEntities(a, map[Symbol]bool{a: true})
	}
}

// binds says whether a port gets an adapter. An interface of the infrastructure's
// or of an adapter's is no port, and neither is what stands for several events.
func (m *model) binds(b Binding) bool {
	port := m.layerOf(b.Port)
	return (port.logic() || port == exemptLayer) && b.To.Package != b.Port.Package && !m.layerOf(b.To).logic() && !m.event(b.Port)
}

func (m *model) finds(rule string, p *Package, at Place, text string) {
	m.findings = append(m.findings, Finding{Rule: rule, At: at, Text: text, pkg: p.Path})
}

func (m *model) own(path string) bool { return under(path, m.code.Module) }

// rel is a package's path in the repository; a foreign one keeps its own.
func (m *model) rel(path string) string {
	if path == m.code.Module {
		return "."
	}
	return strings.TrimPrefix(path, m.code.Module+"/")
}

// under is about import paths. Nothing is under the module's root package: that
// would be everything.
func (m *model) under(path, dir string) bool { return under(m.rel(path), m.rel(dir)) }

func (m *model) layerOf(s Symbol) layer { return m.homes[s.Package].layer }

func (m *model) name(s Symbol) string { return m.rel(s.Package) + "." + s.Name }

// findAggregates takes what a repository saves, and what records events.
func (m *model) findAggregates(p *Package) {
	switch m.homes[p.Path].layer {
	case domainLayer:
		for _, t := range p.Types {
			if embeds(t, ddd("EventRecorder")) {
				m.aggregates[Symbol{p.Path, t.Name}] = true
			}
		}
	case portsLayer:
		for _, f := range p.Funcs {
			port, method, _ := strings.Cut(f.Name, ".")
			if !strings.HasSuffix(port, "Repository") || !changing.MatchString("."+method) {
				continue
			}
			// It comes first: others say who saves, or when. A snapshot does nothing.
			i := slices.IndexFunc(f.Params, func(s Symbol) bool { return m.layerOf(s) == domainLayer && m.types[s].Struct && m.acts(s) })
			if i >= 0 {
				m.aggregates[f.Params[i]] = true
			}
		}
	}
}

// acts says whether a type has methods.
func (m *model) acts(s Symbol) bool {
	for name := range m.funcs {
		if name.owner() == s {
			return true
		}
	}
	return false
}

// findEntities takes what an aggregate holds, however deep, and has an id.
func (m *model) findEntities(in Symbol, seen map[Symbol]bool) {
	for _, f := range m.types[in].Fields {
		for _, s := range f.Types {
			if seen[s] || m.layerOf(s) != domainLayer || m.aggregates[s] {
				continue
			}
			seen[s] = true
			if m.identified(s) {
				m.entities[s] = true
			}
			m.findEntities(s, seen)
		}
	}
}

// identified says whether a type has an id that is its own business. One that
// everybody may set is data, of a value.
func (m *model) identified(s Symbol) bool {
	return slices.ContainsFunc(m.types[s].Fields, func(f Field) bool {
		return f.Name == "id" || f.Name == "state" && slices.ContainsFunc(f.Types, func(in Symbol) bool {
			return slices.ContainsFunc(m.types[in].Fields, func(f Field) bool { return strings.EqualFold(f.Name, "id") })
		})
	})
}

func embeds(t Type, s Symbol) bool {
	return slices.ContainsFunc(t.Fields, func(f Field) bool { return f.Embedded && slices.Contains(f.Types, s) })
}

// domainError says whether a type has the kernel's marker, its own or that of an
// error in it.
func (m *model) domainError(s Symbol) bool { return m.marked(s, map[Symbol]bool{}) }

func (m *model) marked(s Symbol, seen map[Symbol]bool) bool {
	if s == ddd("DomainError") {
		return true
	}
	if seen[s] {
		return false
	}
	seen[s] = true
	return slices.ContainsFunc(m.types[s].Fields, func(f Field) bool {
		return f.Embedded && slices.ContainsFunc(f.Types, func(in Symbol) bool { return m.marked(in, seen) })
	})
}

// event says whether a type is one of the domain's events: the kernel's, or an
// interface that stands for several.
func (m *model) event(s Symbol) bool {
	return s == ddd("Event") || s == ddd("DomainEvent") || m.types[s].Interface && embeds(m.types[s], ddd("DomainEvent"))
}

// speaksOf is the first of some types that a function has as its receiver, or
// takes or returns.
func (m *model) speaksOf(s Symbol, of map[Symbol]bool) (Symbol, bool) {
	if of[s.owner()] {
		return s.owner(), true
	}
	for _, f := range m.funcs[s] {
		for _, t := range slices.Concat(f.Params, f.Results) {
			if of[t] {
				return t, true
			}
		}
	}
	return Symbol{}, false
}

// methods are those of a type, in the order of the code.
func methods(p *Package, name string) []Func {
	return slices.DeleteFunc(slices.Clone(p.Funcs), func(f Func) bool { return (Symbol{p.Path, f.Name}).owner().Name != name })
}

// reached is all that functions use, by themselves and through others of the use-cases.
func (m *model) reached(from []Func) []Use {
	var uses []Use
	seen := map[Symbol]bool{}
	for len(from) > 0 {
		f := from[0]
		from = from[1:]
		for _, u := range f.Uses {
			uses = append(uses, u)
			if m.layerOf(u.Of) == useCaseLayer && !seen[u.Of] {
				seen[u.Of] = true
				from = append(from, m.funcs[u.Of]...)
			}
		}
	}
	return uses
}

// anyLayer says whether the repository has packages of a layer.
func (m *model) anyLayer(l layer) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(m.homes)), func(h home) bool { return h.layer == l })
}

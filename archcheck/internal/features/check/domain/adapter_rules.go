package domain

import "slices"

func (m *model) adapterRules(p *Package, h home) {
	switch h.layer {
	case rootLayer:
		if p.Program && m.anyLayer(useCaseLayer) {
			m.programRule(p)
		}
	case exemptLayer:
		m.importedAdapters(p)
		m.boundHere(p)
	case adapterLayer:
		m.boundHere(p)
		m.handlerRule(p, h)
	case infraLayer:
		m.boundHere(p)
	}
}

// importedAdapters: the direction of the layers says it already for what is in one.
func (m *model) importedAdapters(p *Package) {
	said := map[string]bool{p.Path: true}
	for _, i := range p.Imports {
		met := slices.IndexFunc(m.bindings, func(b Binding) bool { return b.Port.Package == p.Path && b.To.Package == i.Path })
		if met >= 0 && !said[i.Path] {
			said[i.Path] = true
			m.finds(importsAdapter, p, i.At, m.rel(p.Path)+" imports "+m.rel(i.Path)+", which meets its port "+m.bindings[met].Port.Name)
		}
	}
}

// boundHere looks where a port gets its adapter. An adapter may hand itself over,
// and logic would have to import it, against the direction.
func (m *model) boundHere(p *Package) {
	for _, f := range p.Funcs {
		for _, b := range f.Bindings {
			if b.To.Package != p.Path && b.To.Package != b.Port.Package && b.Port.Package != p.Path && m.own(b.To.Package) {
				m.finds(boundOutside, p, b.At, f.Name+" binds "+m.name(b.To)+" to the port "+m.name(b.Port))
			}
		}
	}
}

// handlerRule: an adapter that is bound to no port is there for who comes in,
// and has a use-case for each thing it does.
func (m *model) handlerRule(p *Package, h home) {
	behindPort := func(s Symbol) bool { return m.adapters[s] }
	for _, f := range p.Funcs {
		owner := (Symbol{p.Path, f.Name}).owner()
		if behindPort(owner) || owner == (Symbol{}) && slices.ContainsFunc(p.Types, func(t Type) bool { return behindPort(Symbol{p.Path, t.Name}) }) {
			continue
		}
		for _, u := range f.Uses {
			if to := m.homes[u.Of.Package]; to.layer == portsLayer && to.feature == h.feature && m.types[u.Of.owner()].Interface {
				m.finds(entryPastUseCases, p, u.At, f.Name+" calls the port "+m.name(u.Of)+" and no use-case")
			}
		}
	}
}

// programRule: where there are use-cases, a function of a program either puts
// features together or is an entrypoint, which has nothing to ask of a package
// outside the layers. That can be an adapter, or what the domain may import.
func (m *model) programRule(p *Package) {
	for _, f := range p.Funcs {
		if slices.ContainsFunc(f.Uses, func(u Use) bool { return m.homes[u.Of.Package].feature != "" }) {
			continue
		}
		i := slices.IndexFunc(f.Uses, func(u Use) bool {
			_, shared := m.allowed(u.Of.Package)
			return len(m.funcs[u.Of]) > 0 && m.layerOf(u.Of) == exemptLayer && !shared && !m.hasAdapter(u.Of.Package)
		})
		if i >= 0 {
			m.finds(entryPastUseCases, p, f.Uses[i].At, f.Name+" calls "+m.name(f.Uses[i].Of)+" and no use-case")
		}
	}
}

func (m *model) hasAdapter(path string) bool {
	for s := range m.adapters {
		if s.Package == path {
			return true
		}
	}
	return false
}

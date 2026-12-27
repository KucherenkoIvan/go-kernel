package domain

import "strings"

func (m *model) structureRules(p *Package, h home) {
	if h.layer == noLayer {
		m.finds(outsideLayers, p, p.At, m.rel(p.Path)+" is in none of the layers")
		return
	}
	for _, i := range p.Imports {
		if h.layer != exemptLayer && !m.may(p, h, i.Path) {
			m.finds(m.importRule(h, i.Path), p, i.At, m.rel(p.Path)+" imports "+m.rel(i.Path))
		}
	}
}

// importRule is the sentence that an import is against.
func (m *model) importRule(h home, path string) string {
	switch to := m.homes[path]; {
	case h.feature == "" && to.feature != "":
		return sharedImports
	case to.feature != "" && to.feature != h.feature:
		return featureImports
	case h.layer == domainLayer:
		return domainImports
	case h.layer.logic():
		return applicationImports
	}
	return adapterImports
}

// may says whether a package may import another by the layers they are in.
func (m *model) may(from *Package, h home, path string) bool {
	if e, ok := m.allowed(path); ok && h.layer.logic() {
		m.needed[e] = m.needed[e] || h.layer == domainLayer
		return true
	}
	if !m.own(path) {
		return mayForeign(h, path)
	}
	to := m.homes[path]
	if to.feature != "" && to.feature != h.feature && !from.Program {
		return false
	}
	switch h.layer {
	case domainLayer:
		return to.layer == domainLayer
	case portsLayer:
		return to.layer == domainLayer || to.layer == portsLayer
	case useCaseLayer:
		return to.layer.logic()
	case adapterLayer: // it may be of several packages, one inside the other
		return to.layer != adapterLayer || under(path, from.Path) || under(from.Path, path)
	}
	return true
}

// mayForeign: the domain has a closed list. The docs keep frameworks and
// infrastructure out of the application, which the extended standard library isn't.
func mayForeign(h home, path string) bool {
	if !h.layer.logic() || standard(path) || path == Kernel+"/ddd" {
		return true
	}
	return h.layer != domainLayer && strings.HasPrefix(path, "golang.org/x/")
}

func standard(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

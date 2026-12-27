package domain

import (
	"slices"
	"strings"
)

// layer is a package's place in the service's structure.
type layer int

const (
	noLayer layer = iota
	exemptLayer
	rootLayer
	domainLayer
	portsLayer
	useCaseLayer
	adapterLayer
	infraLayer
)

func (l layer) logic() bool { return l == domainLayer || l == portsLayer || l == useCaseLayer }

// home is where a package belongs. Feature is empty for shared code and programs.
type home struct {
	layer   layer
	feature string
}

var inFeature = []struct {
	path string
	is   layer
}{
	{"domain", domainLayer},
	{"application/ports", portsLayer},
	{"application/usecases", useCaseLayer},
	{"adapters", adapterLayer},
}

var inShared = []struct {
	path string
	is   layer
}{
	{"internal/shared/domain", domainLayer},
	{"internal/shared/ports", portsLayer},
	{"internal/shared/infra", infraLayer},
}

func under(path, dir string) bool { return path == dir || strings.HasPrefix(path, dir+"/") }

// featureIn is the folder in path that holds a domain or an application.
func featureIn(path string) string {
	parts := strings.Split(path, "/")
	if len(parts) > 2 && parts[0] == "internal" && parts[1] == "features" {
		return strings.Join(parts[:3], "/")
	}
	if i := slices.IndexFunc(parts, func(p string) bool { return p == "domain" || p == "application" }); i > 0 && !under(path, "internal/shared") {
		return strings.Join(parts[:i], "/")
	}
	return ""
}

// settle finds the home of each package. An exception that names a package
// itself goes before its place in a layer; one that names a folder above it
// doesn't, so that a new feature in there is held to all the rules at once.
func (m *model) settle() {
	var features []string
	for _, p := range m.code.Packages {
		path := m.rel(p.Path)
		if e, ok := m.exempt(path); ok && e.Where == path {
			continue
		}
		if f := featureIn(path); f != "" && !slices.Contains(features, f) {
			features = append(features, f)
		}
	}
	for _, p := range m.code.Packages {
		path := m.rel(p.Path)
		h := layered(path, p.Program, features)
		if e, ok := m.exempt(path); ok && (h.layer == noLayer || e.Where == path) {
			h = home{layer: exemptLayer}
		}
		if _, ok := m.allowed(p.Path); ok && h.layer == noLayer {
			h = home{layer: exemptLayer}
		}
		m.homes[p.Path] = h
	}
}

func layered(path string, program bool, features []string) home {
	if program {
		return home{layer: rootLayer}
	}
	for _, s := range inShared {
		if under(path, s.path) {
			return home{layer: s.is}
		}
	}
	feature := ""
	for _, f := range features {
		if under(path, f) && len(f) > len(feature) {
			feature = f
		}
	}
	switch {
	case feature == "":
		return home{}
	case path == feature:
		return home{rootLayer, feature}
	}
	for _, l := range inFeature {
		if under(path, feature+"/"+l.path) {
			return home{l.is, feature}
		}
	}
	return home{}
}

// product keeps what the programs in cmd/ or the root link, and what is in a layer.
func (m *model) product() {
	linked := map[string]bool{}
	byPath := map[string]*Package{}
	for _, p := range m.code.Packages {
		byPath[p.Path] = p
	}
	var link func(path string)
	link = func(path string) {
		if p := byPath[path]; p != nil && !linked[path] {
			linked[path] = true
			for _, i := range p.Imports {
				link(i.Path)
			}
		}
	}
	for _, p := range m.code.Packages {
		if p.Program && (m.rel(p.Path) == "." || under(m.rel(p.Path), "cmd")) || !p.Program && m.homes[p.Path].layer >= rootLayer {
			link(p.Path)
		}
	}
	for _, p := range m.code.Packages {
		if !linked[p.Path] {
			continue
		}
		m.packages = append(m.packages, p)
		if e, ok := m.exempt(m.rel(p.Path)); ok && m.homes[p.Path].layer == exemptLayer {
			m.needed[e] = true
		}
	}
}

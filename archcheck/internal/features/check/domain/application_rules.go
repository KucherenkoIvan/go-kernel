package domain

import (
	"go/token"
	"maps"
	"regexp"
	"slices"
	"strings"
)

type useCaseKind int

const (
	noKind useCaseKind = iota
	command
	query
	policy
	projector
)

var kinds = []struct {
	name *regexp.Regexp
	is   useCaseKind
}{
	{regexp.MustCompile(`Commands?$`), command},
	{regexp.MustCompile(`Quer(y|ies)$`), query},
	{regexp.MustCompile(`Polic(y|ies)$`), policy},
	{regexp.MustCompile(`Projectors?$`), projector},
}

// kindOf is what a type of the use-cases is, by its name.
func (m *model) kindOf(s Symbol) useCaseKind {
	if m.layerOf(s) == useCaseLayer {
		for _, k := range kinds {
			if k.name.MatchString(s.Name) {
				return k.is
			}
		}
	}
	return noKind
}

func (m *model) applicationRules(p *Package, h home) {
	if h.layer.logic() || h.layer == exemptLayer && len(m.portsOf(p)) > 0 {
		m.hostRule(p)
	}
	if h.layer == domainLayer || h.layer == useCaseLayer {
		m.portPlaces(p)
	}
	if h.layer != useCaseLayer {
		return
	}
	for _, t := range p.Types {
		s := Symbol{p.Path, t.Name}
		does := slices.DeleteFunc(methods(p, t.Name), func(f Func) bool { return !token.IsExported(f.Name[len(t.Name)+1:]) })
		if !token.IsExported(t.Name) || len(does) == 0 {
			continue
		}
		if kind := m.kindOf(s); kind != noKind {
			for _, f := range does {
				if m.handles(f) {
					m.kindRules(p, kind, f)
				}
			}
		} else if slices.ContainsFunc(t.Fields, func(f Field) bool { return slices.ContainsFunc(f.Types, m.dependency) }) {
			m.finds(useCaseNoKind, p, t.At, t.Name+" is no ...Command, ...Query, ...Policy or ...Projector")
		}
	}
	for _, f := range p.Funcs {
		if token.IsExported(f.Name) && !strings.Contains(f.Name, ".") && slices.ContainsFunc(f.Params, m.dependency) &&
			!slices.ContainsFunc(f.Results, func(s Symbol) bool { return s.Package == p.Path }) {
			m.finds(useCaseNoKind, p, f.At, f.Name+" is a function that takes a port: a use-case is a type")
		}
	}
}

// handles says whether a method of a use-case is one that is asked for something,
// and not just there, as a String is.
func (m *model) handles(f Func) bool {
	return strings.HasSuffix(f.Name, ".Execute") || strings.HasSuffix(f.Name, ".Handle") ||
		slices.ContainsFunc(m.reached([]Func{f}), func(u Use) bool {
			_, loaded := m.speaksOf(u.Of, m.withEntities())
			return loaded || m.layerOf(u.Of) == portsLayer
		})
}

// dependency says whether a type is what use-cases are built from: a port, or
// another use-case.
func (m *model) dependency(s Symbol) bool {
	switch s {
	case ddd("TxManager"), ddd("Clock"), ddd("IDGenerator"):
		return true
	}
	l := m.layerOf(s)
	return m.types[s].Interface && (l == portsLayer || l == useCaseLayer) || m.kindOf(s) != noKind
}

var changing = regexp.MustCompile(`\.(Save|Upsert|Insert|Create|Update|Put|Set|Add|Store|Write|Delete|Remove|Publish)([A-Z]\w*)?$`)

// kindRules looks at one method: a type may have several, all of its kind.
func (m *model) kindRules(p *Package, kind useCaseKind, f Func) {
	self := Symbol{p.Path, f.Name}
	loaded := m.aggregates
	if kind != command { // these have no business with a part of one either
		loaded = m.withEntities()
	}
	var acts, commands, changes *Use
	gateway := false
	var on Symbol
	for _, u := range m.reached([]Func{f}) {
		if a, ok := m.speaksOf(u.Of, loaded); ok && acts == nil {
			acts, on = &u, a
		}
		if m.kindOf(u.Of.owner()) == command && u.Of.owner() != self.owner() && commands == nil {
			commands = &u
		}
		gateway = gateway || m.layerOf(u.Of) == portsLayer && strings.HasSuffix(u.Of.owner().Name, "Gateway")
		if m.layerOf(u.Of) == portsLayer && changing.MatchString(u.Of.Name) && changes == nil {
			changes = &u
		}
	}
	switch kind {
	case command: // the docs have one that only tells another service something
		if acts == nil && !gateway {
			m.finds(commandAlone, p, f.At, f.Name+" works with no aggregate")
		}
	case query:
		if acts != nil {
			m.finds(queryAggregate, p, acts.At, f.Name+" works on "+m.name(on))
		}
		if changes == nil {
			changes = commands
		}
		if changes != nil {
			m.finds(queryChanges, p, changes.At, f.Name+" changes state by "+m.name(changes.Of))
		}
	case policy:
		if commands == nil {
			m.finds(policyIdle, p, f.At, f.Name+" calls no command")
		}
	case projector:
		if commands != nil {
			m.finds(projectorActs, p, commands.At, f.Name+" calls the command "+m.name(commands.Of.owner()))
		} else if acts != nil {
			m.finds(projectorActs, p, acts.At, f.Name+" works on "+m.name(on))
		}
	}
	if (kind == policy || kind == projector) && !m.takesMessage(f) {
		m.finds(reactsToNothing, p, f.At, f.Name+" takes no event")
	}
}

func (m *model) withEntities() map[Symbol]bool {
	all := maps.Clone(m.aggregates)
	maps.Copy(all, m.entities)
	return all
}

// takesMessage says whether a method takes an event, or what an adapter made of one
// from another service.
func (m *model) takesMessage(f Func) bool {
	return slices.ContainsFunc(f.Params, func(s Symbol) bool {
		return m.event(s) || m.types[s].Struct || !m.own(s.Package) && s.Package != "context"
	})
}

// portPlaces finds interfaces of the logic that something outside of it is bound to.
func (m *model) portPlaces(p *Package) {
	for _, t := range p.Types {
		s := Symbol{p.Path, t.Name}
		if t.Interface && slices.ContainsFunc(m.bindings, func(b Binding) bool { return b.Port == s }) {
			m.finds(portElsewhere, p, t.At, t.Name+" is a port outside application/ports")
		}
	}
}

var host = []struct {
	packages, names *regexp.Regexp
	is              string
}{
	{regexp.MustCompile(`^(os|path/filepath)$`), regexp.MustCompile(`^(ReadFile|WriteFile|Open|OpenFile|OpenRoot|OpenInRoot|Create|CreateTemp|CopyFS|Remove|RemoveAll|Rename|Mkdir|MkdirAll|MkdirTemp|Stat|Lstat|ReadDir|Chmod|Chown|Lchown|Chtimes|Link|Symlink|Readlink|Truncate|DirFS|WalkDir|Walk|Glob|EvalSymlinks|Root\.\w+)$`), "files"},
	{regexp.MustCompile(`^(os|os/exec)$`), regexp.MustCompile(`^(Command|CommandContext|LookPath|StartProcess|FindProcess)$`), "programs"},
	{regexp.MustCompile(`^(net|crypto/tls)$`), regexp.MustCompile(`^(Dial\w*|Listen\w*|Lookup\w*|Interface\w*|File(Conn|Listener|PacketConn)|Interface\.\w+|Dialer\.Dial\w*|ListenConfig\.Listen\w*|Resolver\.Lookup\w*)$`), "the network"},
	{regexp.MustCompile(`^net/http$`), regexp.MustCompile(`^(Get|Head|Post|PostForm|ListenAndServe\w*|Serve|ServeTLS|Client\.(Do|Get|Head|Post|PostForm)|Server\.(ListenAndServe|Serve)\w*)$`), "the network"},
	{regexp.MustCompile(`^database/sql$`), regexp.MustCompile(`^(Open|OpenDB|(DB|Tx|Conn|Stmt)\.\w+)$`), "a database"},
	{regexp.MustCompile(`^(syscall|golang\.org/x/sys/.+)$`), regexp.MustCompile(`^\w+$`), "system calls"},
}

// harmless functions of the system packages only turn one value into another.
var harmless = regexp.MustCompile(`^(ByteSliceFromString|BytePtrFromString|StringTo\w+|\w*UTF16\w*|Cmsg\w+|\w+Name|Parse\w+)$`)

func (m *model) hostRule(p *Package) {
	for _, f := range p.Funcs {
		if m.layerOf(Symbol{Package: p.Path}) == exemptLayer && m.adapters[(Symbol{p.Path, f.Name}).owner()] { // it meets another package's port
			continue
		}
		for _, u := range f.Uses {
			for _, h := range host {
				if h.packages.MatchString(u.Of.Package) && h.names.MatchString(u.Of.Name) && !harmless.MatchString(u.Of.Name) {
					m.finds(logicReachesHost, p, u.At, f.Name+" reaches "+h.is+" itself, by "+u.Of.Package+"."+u.Of.Name)
				}
			}
		}
	}
}

// eventRules look for a handler of each event the domain makes. One that leaves the
// process can have a handler that nobody sees here.
func (m *model) eventRules() {
	handled := map[string]bool{}
	for _, b := range m.bindings {
		if m.takesEvents(b.Port) && b.To != (Symbol{Kernel + "/events", "ChannelPublisher"}) {
			return
		}
	}
	for _, p := range m.packages {
		for _, f := range p.Funcs {
			for _, s := range f.Subscriptions {
				if len(s.Events) == 0 {
					return
				}
				for _, e := range s.Events {
					handled[e] = true
				}
			}
		}
	}
	for _, p := range m.packages {
		if m.homes[p.Path].layer != domainLayer {
			continue
		}
		for _, f := range p.Funcs {
			for _, u := range f.Uses {
				if newEvent(u.Of) && u.Text != "" && !handled[u.Text] {
					m.finds(eventUnhandled, p, u.At, f.Name+" makes the event "+u.Text+", which nothing handles")
				}
			}
		}
	}
}

// takesEvents says whether a port is one that events are published through.
func (m *model) takesEvents(port Symbol) bool {
	for name, fs := range m.funcs {
		if name.owner() == port && m.layerOf(port) == portsLayer && slices.ContainsFunc(fs, func(f Func) bool { return slices.ContainsFunc(f.Params, m.event) }) {
			return true
		}
	}
	return false
}

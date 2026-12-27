package gocode

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/domain"
)

// reading is one file on its way into the domain's code.
type reading struct {
	*collector
	fset *token.FileSet
	info *types.Info
	into *domain.Package
}

func (r *reading) at(pos token.Pos) domain.Place {
	p := r.fset.Position(pos)
	name, err := filepath.Rel(r.dir, p.Filename)
	if err != nil {
		name = p.Filename
	}
	return domain.Place{File: filepath.ToSlash(name), Line: p.Line}
}

func (r *reading) lines(n ast.Node) int { return r.at(n.End()).Line - r.at(n.Pos()).Line + 1 }

func (r *reading) file(file *ast.File) {
	if at := r.at(file.Package); r.into.At.File == "" || at.File < r.into.At.File {
		r.into.At = at
	}
	for _, i := range file.Imports {
		if path, err := strconv.Unquote(i.Path.Value); err == nil {
			r.into.Imports = append(r.into.Imports, domain.Import{Path: path, At: r.at(i.Pos())})
		}
	}
	r.exceptions(file)
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			obj := r.info.Defs[d.Name].(*types.Func)
			f := r.signature(obj)
			f.Lines = r.lines(d)
			if d.Body != nil {
				if len(d.Body.List) == 1 {
					f.Makes = r.returned(d.Body.List[0])
				}
				r.body(&f, d.Body, obj.Signature())
			}
			r.into.Funcs = append(r.into.Funcs, f)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					r.typeSpec(spec)
				case *ast.ValueSpec:
					f := domain.Func{Name: spec.Names[0].Name, At: r.at(spec.Pos())}
					if len(spec.Values) == 1 {
						f.Makes = r.makes(spec.Values[0])
					}
					r.body(&f, spec, nil)
					r.into.Funcs = append(r.into.Funcs, f)
				}
			}
		}
	}
}

// exceptions finds the comments for the checker. One is for the code in its own
// line, or else for the next.
func (r *reading) exceptions(file *ast.File) {
	var all []domain.Exception
	for _, group := range file.Comments {
		for _, c := range group.List {
			if text, ok := strings.CutPrefix(c.Text, "//archcheck:"); ok {
				e := domain.Exception{At: r.at(c.Pos())}
				e.Word, e.Reason = cut(text)
				if e.Word == domain.Ignore {
					e.Rule, e.Reason = cut(e.Reason)
				}
				all = append(all, e)
			}
		}
	}
	if len(all) == 0 {
		return
	}
	var code []int
	ast.Inspect(file, func(n ast.Node) bool {
		switch n.(type) {
		case nil:
		case *ast.CommentGroup:
			return false
		default:
			code = append(code, r.at(n.Pos()).Line, r.at(n.End()).Line)
		}
		return true
	})
	slices.Sort(code)
	for _, e := range all {
		if at, _ := slices.BinarySearch(code, e.At.Line); at < len(code) {
			e.Line = code[at]
		}
		if e.At.Line < r.at(file.Package).Line {
			e.Package = r.into.Path
		}
		r.into.Exceptions = append(r.into.Exceptions, e)
	}
}

// cut takes the first word off a text.
func cut(text string) (word, rest string) {
	word, rest, _ = strings.Cut(strings.TrimSpace(text), " ")
	return word, strings.TrimSpace(rest)
}

func (r *reading) signature(f *types.Func) domain.Func {
	return domain.Func{
		Name: symbolOf(f).Name, At: r.at(f.Pos()),
		Params: named(f.Signature().Params()), Results: named(f.Signature().Results()),
	}
}

func (r *reading) typeSpec(spec *ast.TypeSpec) {
	obj := r.info.Defs[spec.Name].(*types.TypeName)
	if obj.IsAlias() {
		return
	}
	t := domain.Type{Name: obj.Name(), At: r.at(spec.Pos()), Lines: r.lines(spec)}
	switch of := obj.Type().Underlying().(type) {
	case *types.Struct:
		t.Struct = true
		for f := range of.Fields() {
			t.Fields = append(t.Fields, domain.Field{Name: f.Name(), Embedded: f.Embedded(), Types: named(f.Type())})
		}
	case *types.Interface:
		t.Interface = true
		for e := range of.EmbeddedTypes() {
			t.Fields = append(t.Fields, domain.Field{Embedded: true, Types: named(e)})
		}
		for m := range of.ExplicitMethods() {
			r.into.Funcs = append(r.into.Funcs, r.signature(m))
		}
	}
	r.into.Types = append(r.into.Types, t)
}

// symbolOf names a function by the type it was declared on, not by an instance.
func symbolOf(f *types.Func) domain.Symbol {
	s := domain.Symbol{Name: f.Name()}
	if f.Pkg() != nil {
		s.Package = f.Pkg().Path()
	}
	if recv := f.Signature().Recv(); recv != nil {
		if t := typeOf(recv.Type()); t.Name != "" {
			s.Name = t.Name + "." + s.Name
		}
	}
	return s
}

// typeOf is the declared type behind a pointer, if it is one.
func typeOf(t types.Type) domain.Symbol {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil {
		return domain.Symbol{}
	}
	return domain.Symbol{Package: n.Obj().Pkg().Path(), Name: n.Obj().Name()}
}

// named are all the declared types in a type, outside of function types.
func named(t types.Type) []domain.Symbol {
	var out []domain.Symbol
	switch t := types.Unalias(t).(type) {
	case *types.Named:
		if s := typeOf(t); s.Name != "" {
			out = append(out, s)
		}
		for a := range t.TypeArgs().Types() {
			out = append(out, named(a)...)
		}
	case *types.Tuple:
		for v := range t.Variables() {
			out = append(out, named(v.Type())...)
		}
	case *types.Map:
		out = append(named(t.Key()), named(t.Elem())...)
	case *types.Struct:
		for f := range t.Fields() {
			out = append(out, named(f.Type())...)
		}
	case interface{ Elem() types.Type }: // pointer, slice, array, channel
		out = named(t.Elem())
	}
	return out
}

func (r *reading) text(e ast.Expr) string {
	if v := r.info.Types[e].Value; v != nil && v.Kind() == constant.String {
		return constant.StringVal(v)
	}
	return ""
}

// returned is what a statement does that only returns one value.
func (r *reading) returned(s ast.Stmt) domain.Symbol {
	if ret, ok := s.(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
		return r.makes(ret.Results[0])
	}
	return domain.Symbol{}
}

// makes is the type that an expression is a new value of, or the function that it
// calls for one.
func (r *reading) makes(e ast.Expr) domain.Symbol {
	e = ast.Unparen(e)
	if u, ok := e.(*ast.UnaryExpr); ok {
		e = u.X
	}
	switch e := e.(type) {
	case *ast.CompositeLit:
		return typeOf(r.info.TypeOf(e))
	case *ast.CallExpr:
		if id := called(e.Fun); id != nil {
			if f, ok := r.info.Uses[id].(*types.Func); ok {
				return symbolOf(f.Origin())
			}
		}
	}
	return domain.Symbol{}
}

// body reads what a function does. The signature is that of its return statements.
func (r *reading) body(f *domain.Func, n ast.Node, sig *types.Signature) {
	texts := map[*ast.Ident]string{}
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			if n.Body != nil {
				r.body(f, n.Body, r.info.TypeOf(n).(*types.Signature))
			}
			return false
		case *ast.CallExpr:
			if len(n.Args) > 0 {
				if id := called(n.Fun); id != nil {
					texts[id] = r.text(n.Args[0])
				}
			}
		case *ast.Ident:
			if fn, ok := r.info.Uses[n].(*types.Func); ok {
				f.Uses = append(f.Uses, domain.Use{Of: symbolOf(fn.Origin()), At: r.at(n.Pos()), Text: texts[n]})
			}
		case *ast.CompositeLit:
			if s, ok := r.subscription(n); ok {
				f.Subscriptions = append(f.Subscriptions, s)
			}
		}
		r.bindings(f, n, sig)
		return true
	})
	m := making{reading: r, into: f, from: map[types.Object][]domain.Symbol{}}
	if block, ok := n.(*ast.BlockStmt); ok {
		m.block(block.List, nil)
	} else {
		m.made(n, nil)
	}
}

// called is the name in the function part of a call.
func called(fun ast.Expr) *ast.Ident {
	switch fun := ast.Unparen(fun).(type) {
	case *ast.Ident:
		return fun
	case *ast.SelectorExpr:
		return fun.Sel
	case *ast.IndexExpr:
		return called(fun.X)
	case *ast.IndexListExpr:
		return called(fun.X)
	}
	return nil
}

func (r *reading) subscription(lit *ast.CompositeLit) (domain.Subscription, bool) {
	if typeOf(r.info.TypeOf(lit)) != (domain.Symbol{Package: domain.Kernel + "/events", Name: "Handler"}) {
		return domain.Subscription{}, false
	}
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok || kv.Key.(*ast.Ident).Name != "Events" {
			continue
		}
		list, ok := kv.Value.(*ast.CompositeLit)
		if !ok {
			break
		}
		var s domain.Subscription
		for _, e := range list.Elts {
			text := r.text(e)
			if text == "" { // known only at run time: it may be any
				return domain.Subscription{}, true
			}
			s.Events = append(s.Events, text)
		}
		return s, true
	}
	return domain.Subscription{}, true
}

// bindings finds where a value becomes one of the module's interfaces, said or not.
func (r *reading) bindings(f *domain.Func, n ast.Node, sig *types.Signature) {
	switch n := n.(type) {
	case *ast.CallExpr:
		fun := r.info.TypeOf(n.Fun)
		if r.info.Types[n.Fun].IsType() {
			r.bind(f, fun, n.Args[0])
		} else if s, ok := fun.Underlying().(*types.Signature); ok {
			r.arguments(f, s, n)
		}
	case *ast.ReturnStmt:
		if sig != nil && len(n.Results) == sig.Results().Len() {
			for i, e := range n.Results {
				r.bind(f, sig.Results().At(i).Type(), e)
			}
		}
	case *ast.AssignStmt:
		if len(n.Lhs) == len(n.Rhs) {
			for i, e := range n.Rhs {
				r.bind(f, r.info.TypeOf(n.Lhs[i]), e)
			}
		} else if all, ok := r.info.TypeOf(n.Rhs[0]).(*types.Tuple); ok {
			for i, to := range n.Lhs {
				r.becomes(f, r.info.TypeOf(to), all.At(i).Type(), n.Pos())
			}
		}
	case *ast.ValueSpec:
		if n.Type != nil {
			for _, e := range n.Values {
				r.bind(f, r.info.TypeOf(n.Type), e)
			}
		}
	case *ast.SendStmt:
		if c, ok := r.info.TypeOf(n.Chan).Underlying().(*types.Chan); ok {
			r.bind(f, c.Elem(), n.Value)
		}
	case *ast.CompositeLit:
		r.elements(f, n)
	}
}

func (r *reading) arguments(f *domain.Func, s *types.Signature, call *ast.CallExpr) {
	for i, e := range call.Args {
		last := s.Params().Len() - 1
		if s.Variadic() && i >= last && !call.Ellipsis.IsValid() {
			if of, ok := s.Params().At(last).Type().Underlying().(*types.Slice); ok {
				r.bind(f, of.Elem(), e)
			}
		} else if i <= last {
			r.bind(f, s.Params().At(i).Type(), e)
		}
	}
}

func (r *reading) elements(f *domain.Func, lit *ast.CompositeLit) {
	t := r.info.TypeOf(lit).Underlying()
	if p, ok := t.(*types.Pointer); ok { // {...} in a list of pointers
		t = p.Elem().Underlying()
	}
	for i, e := range lit.Elts {
		kv, keyed := e.(*ast.KeyValueExpr)
		if keyed {
			e = kv.Value
		}
		switch t := t.(type) {
		case *types.Struct:
			if keyed {
				r.bind(f, r.info.ObjectOf(kv.Key.(*ast.Ident)).Type(), e)
			} else {
				r.bind(f, t.Field(i).Type(), e)
			}
		case interface{ Elem() types.Type }:
			r.bind(f, t.Elem(), e)
		}
	}
}

func (r *reading) bind(f *domain.Func, to types.Type, e ast.Expr) {
	r.becomes(f, to, r.info.TypeOf(e), e.Pos())
}

func (r *reading) becomes(f *domain.Func, to, value types.Type, at token.Pos) {
	if to == nil || value == nil || !types.IsInterface(to) || types.IsInterface(value) {
		return
	}
	port, adapter := typeOf(to), typeOf(value)
	if port.Name == "" || adapter.Name == "" || !r.own(port.Package) {
		return
	}
	f.Bindings = append(f.Bindings, domain.Binding{Port: port, To: adapter, At: r.at(at)})
}

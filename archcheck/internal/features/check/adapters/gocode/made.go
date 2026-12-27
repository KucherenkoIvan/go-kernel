package gocode

import (
	"go/ast"
	"go/token"
	"go/types"

	"github.com/KucherenkoIvan/go-kernel/archcheck/internal/features/check/domain"
)

// making finds the values that a function makes and the condition for each: that
// of the branch it is in, or of one before it that left the function. Only the
// nearest counts, the ones around it decide on something else.
type making struct {
	*reading
	into *domain.Func
	from map[types.Object][]domain.Symbol // what a local variable was read from
}

func (r *making) block(list []ast.Stmt, on []domain.Symbol) {
	for _, s := range list {
		switch s := s.(type) {
		case *ast.IfStmt:
			on = append(on[:len(on):len(on)], r.branch(s)...)
		case *ast.SwitchStmt:
			r.first(s.Init)
			tag := r.reads(s.Tag)
			for _, c := range s.Body.List {
				clause := c.(*ast.CaseClause)
				var cases []domain.Symbol
				for _, e := range clause.List {
					cases = append(cases, r.reads(e)...)
				}
				r.block(clause.Body, append(cases, tag...))
			}
		case *ast.TypeSwitchStmt:
			r.clauses(s.Body)
		case *ast.SelectStmt:
			r.clauses(s.Body)
		case *ast.ForStmt:
			r.block(s.Body.List, nil)
		case *ast.RangeStmt:
			for _, v := range []ast.Expr{s.Key, s.Value} {
				r.remember(v, s.X)
			}
			r.block(s.Body.List, nil)
		case *ast.BlockStmt:
			r.block(s.List, on)
		case *ast.LabeledStmt:
			r.block([]ast.Stmt{s.Stmt}, on)
		default:
			r.first(s)
			r.made(s, on)
		}
	}
}

func (r *making) clauses(body *ast.BlockStmt) {
	for _, c := range body.List {
		switch c := c.(type) {
		case *ast.CaseClause:
			r.block(c.Body, nil)
		case *ast.CommClause:
			r.block(c.Body, nil)
		}
	}
}

// branch returns what its condition reads, if what follows depends on it.
func (r *making) branch(s *ast.IfStmt) []domain.Symbol {
	if s.Init != nil {
		r.first(s.Init)
		r.made(s.Init, nil)
	}
	r.made(s.Cond, nil)
	on := r.reads(s.Cond)
	r.block(s.Body.List, on)
	if s.Else != nil {
		r.block([]ast.Stmt{s.Else}, on)
	}
	if n := len(s.Body.List); n > 0 {
		switch s.Body.List[n-1].(type) {
		case *ast.ReturnStmt, *ast.BranchStmt:
			return on
		}
	}
	return nil
}

func (r *making) made(in ast.Node, on []domain.Symbol) {
	add := func(what domain.Symbol, n ast.Node) {
		if r.own(what.Package) {
			r.into.Made = append(r.into.Made, domain.Made{Of: what, On: on, At: r.at(n.Pos())})
		}
	}
	_, returns := in.(*ast.ReturnStmt)
	ast.Inspect(in, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit: // it is read by itself
			return false
		case *ast.BinaryExpr:
			return n.Op != token.EQL && n.Op != token.NEQ
		case *ast.Ident:
			if v, ok := r.info.Uses[n].(*types.Var); ok && returns && v.Pkg() != nil && v.Parent() == v.Pkg().Scope() {
				add(domain.Symbol{Package: v.Pkg().Path(), Name: v.Name()}, n)
			}
		case *ast.CompositeLit:
			add(typeOf(r.info.TypeOf(n)), n)
		case *ast.CallExpr:
			id := called(n.Fun)
			if id == nil {
				return true
			}
			if fn, ok := r.info.Uses[id].(*types.Func); ok {
				s := symbolOf(fn.Origin())
				if s.Package == "errors" && s.Name != "Join" { // Is and As only compare with it
					return false
				}
				add(s, n)
			} else if id.Name == "new" && r.info.Types[n.Fun].IsBuiltin() {
				add(typeOf(r.info.TypeOf(n)), n)
			}
		}
		return true
	})
}

// first looks at what a statement gives to local variables.
func (r *making) first(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.AssignStmt:
		for i, to := range s.Lhs {
			r.remember(to, s.Rhs[min(i, len(s.Rhs)-1)])
		}
	case *ast.DeclStmt:
		for _, spec := range s.Decl.(*ast.GenDecl).Specs {
			if v, ok := spec.(*ast.ValueSpec); ok && len(v.Values) > 0 {
				for i, to := range v.Names {
					r.remember(to, v.Values[min(i, len(v.Values)-1)])
				}
			}
		}
	}
}

// remember what a variable was read from, unless it is an error: that says that
// something failed, and nothing about a state.
func (r *making) remember(to, from ast.Expr) {
	if id, ok := to.(*ast.Ident); ok {
		if v := r.info.ObjectOf(id); v != nil && !types.Identical(v.Type(), types.Universe.Lookup("error").Type()) {
			r.from[v] = r.reads(from)
		}
	}
}

// reads are the types whose fields or methods an expression reads. What a port
// answers is its own, whatever it was asked with.
func (r *making) reads(e ast.Expr) []domain.Symbol {
	var out []domain.Symbol
	if e == nil {
		return nil
	}
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			if f, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr); ok {
				if s := r.info.Selections[f]; s != nil && types.IsInterface(s.Recv()) {
					return false
				}
			}
		case *ast.SelectorExpr:
			if s := r.info.Selections[n]; s != nil {
				if t := typeOf(s.Recv()); t.Name != "" {
					out = append(out, t)
				}
			}
		case *ast.Ident:
			out = append(out, r.from[r.info.ObjectOf(n)]...)
		}
		return true
	})
	return out
}

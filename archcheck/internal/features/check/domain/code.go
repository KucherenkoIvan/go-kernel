// Package domain says what the kernel's architecture asks of code, and where
// code leaves it.
package domain

import "strings"

// Kernel is the module whose ddd and events packages the rules know.
const Kernel = "github.com/KucherenkoIvan/go-kernel"

// Code is what the rules ask about a repository, on all systems together.
type Code struct {
	Module   string
	Packages []*Package
}

type Place struct {
	File string // in the repository
	Line int
}

// Symbol is a type or a function by its package's import path; a method's Name
// is "Type.Method".
type Symbol struct{ Package, Name string }

type Package struct {
	Path       string // for imports
	Program    bool
	At         Place
	Imports    []Import
	Types      []Type
	Funcs      []Func
	Exceptions []Exception
}

type Import struct {
	Path string
	At   Place
}

type Type struct {
	Name      string
	At        Place
	Lines     int
	Struct    bool
	Interface bool
	Fields    []Field // an interface's are what it embeds
}

type Field struct {
	Name     string
	Embedded bool
	Types    []Symbol // all the types that its type names
}

// Func is a function, a method, one that an interface asks for, or the value of
// a package's variable. What closures in it do is its own.
type Func struct {
	Name            string
	At              Place
	Lines           int
	Params, Results []Symbol
	Uses            []Use
	Bindings        []Binding
	Made            []Made
	Subscriptions   []Subscription
	// Makes is the type of the value it returns, or the function that makes that,
	// when it does nothing else.
	Makes Symbol
}

// Use is a function that is called, or handed on.
type Use struct {
	Of   Symbol
	At   Place
	Text string // its first argument, when that is a constant string
}

// Binding is the place where a value becomes an interface of the module's own.
type Binding struct {
	Port, To Symbol
	At       Place
}

// Made is a value that a function makes.
type Made struct {
	// Of is its type, a function of the module's that may do nothing but make it,
	// or a variable of a package that is returned.
	Of Symbol
	// On are the types whose fields or methods the condition reads that it is
	// made under.
	On []Symbol
	At Place
}

// Subscription is a handler given to the kernel's events package.
type Subscription struct{ Events []string } // none: it handles all

// Exception is a comment that starts with "//archcheck:" and a word.
type Exception struct {
	Word    string
	Rule    string // for the word ignore
	Reason  string
	At      Place
	Line    int    // of the code it is for
	Package string // the import path, when that code is the package clause
}

// owner is the type that a method belongs to.
func (s Symbol) owner() Symbol {
	name, _, method := strings.Cut(s.Name, ".")
	if !method {
		return Symbol{}
	}
	return Symbol{s.Package, name}
}

func ddd(name string) Symbol { return Symbol{Kernel + "/ddd", name} }

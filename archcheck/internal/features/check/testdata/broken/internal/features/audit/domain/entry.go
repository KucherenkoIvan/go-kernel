package domain

import "github.com/KucherenkoIvan/go-kernel/ddd"

type Entry struct{ id string }

// Actor is a value.
type Actor struct{ name string }

func (a Actor) Name() string { return a.name }

type Ring struct{ *Chain }

type Chain struct{ *Ring }

// NewEntry breaks a rule that the exceptions file takes back for the whole feature.
func NewEntry() *Entry { return &Entry{ddd.NewEntityID()} }

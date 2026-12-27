package domain

import "github.com/KucherenkoIvan/go-kernel/ddd"

type Entry struct{ id string }

// NewEntry breaks a rule that the exceptions file takes back for the whole feature.
func NewEntry() *Entry { return &Entry{ddd.NewEntityID()} }

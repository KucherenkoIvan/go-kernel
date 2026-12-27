package domain

// Line is an entity: only its order works with it.
type Line struct {
	id    string
	count int
}

func (l *Line) check() error {
	if l.count == 0 {
		return &EmptyLineError{Line: l.id}
	}
	return nil
}

// Note is a snapshot: everybody may read it.
type Note struct{ ID, Text string }

// Reference is a value: its id is data.
type Reference struct{ ID string }

func (r Reference) Short() string { return r.ID[:1] }

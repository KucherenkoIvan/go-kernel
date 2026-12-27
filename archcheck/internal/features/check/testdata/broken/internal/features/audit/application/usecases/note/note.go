package note

import (
	"os"

	"example.com/broken/internal/features/audit/application/ports"
	"example.com/broken/internal/features/audit/domain"
)

type NoteCommand struct{ entries ports.EntryRepository }

func (c *NoteCommand) Execute(by domain.Actor) error {
	return c.entries.Create(domain.NewEntry(), by)
}

type ActorQuery struct{}

// Execute works with a value.
func (q *ActorQuery) Execute(by domain.Actor) string { return by.Name() }

func (q *ActorQuery) File() error { return os.Remove("actors") } // want logic-reaches-host

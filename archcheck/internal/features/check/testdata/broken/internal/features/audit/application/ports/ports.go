package ports

import "example.com/broken/internal/features/audit/domain"

type EntryRepository interface {
	Create(e *domain.Entry, by domain.Actor) error
}

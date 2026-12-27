// Package audit has little of its own, for another feature to reach into.
//
//archcheck:ignore domain-clock a rule that is broken nowhere here, want exception-unneeded
//archcheck:ignore domain-id ids of the old kind
package audit

import "example.com/broken/internal/features/audit/domain"

func New() *domain.Entry { return domain.NewEntry() }

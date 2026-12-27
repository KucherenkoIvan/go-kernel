// Package audit has little of its own, for another feature to reach into.
package audit

import "example.com/broken/internal/features/audit/domain"

func New() *domain.Entry { return domain.NewEntry() }

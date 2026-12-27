package clock

import "example.com/broken/internal/features/audit" // want shared-imports

var _ = audit.New

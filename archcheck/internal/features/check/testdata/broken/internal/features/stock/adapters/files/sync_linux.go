package files

import "example.com/broken/internal/features/stock/domain"

func sync() error { return domain.EmptyError{} } // want domain-error-in-adapter

var _ = sync

package domain

import "github.com/KucherenkoIvan/go-kernel/requestid" //archcheck:ignore domain-imports a package that isn't this module's

type Country string

var _ = requestid.Header

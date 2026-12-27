package domain

import "github.com/KucherenkoIvan/go-kernel/health" //archcheck:ignore domain-imports a package that isn't this module's

type Country string

var _ *health.Checker

// Package domain is of a feature under a package that is outside the layers.
package domain

import "os"

func Late() error { return os.Remove("late") } // want logic-reaches-host

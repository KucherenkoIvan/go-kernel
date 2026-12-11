package health

import (
	"testing"
	"time"
)

// SetCheckTimeout shrinks the per-check timeout for one test.
func SetCheckTimeout(tb testing.TB, d time.Duration) {
	old := checkTimeout
	checkTimeout = d
	tb.Cleanup(func() { checkTimeout = old })
}

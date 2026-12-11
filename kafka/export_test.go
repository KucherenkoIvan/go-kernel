package kafka

import (
	"testing"
	"time"
)

// SetRetryBase shrinks the retry backoff for one test.
func SetRetryBase(tb testing.TB, d time.Duration) {
	old := retryBase
	retryBase = d
	tb.Cleanup(func() { retryBase = old })
}

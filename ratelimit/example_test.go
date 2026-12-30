package ratelimit_test

import (
	"context"
	"fmt"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ratelimit"
)

func Example() {
	ctx := context.Background()
	logins := ratelimit.NewInMemory(ratelimit.Per(2, time.Hour))

	for range 3 {
		ok, retryAfter := logins.Allow(ctx, "alice")
		fmt.Println(ok, retryAfter.Round(time.Minute))
	}
	ok, _ := logins.Allow(ctx, "bob") // has a bucket of their own
	fmt.Println(ok)
	// Output:
	// true 0s
	// true 0s
	// false 30m0s
	// true
}

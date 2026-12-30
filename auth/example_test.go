package auth_test

import (
	"context"
	"fmt"

	"github.com/KucherenkoIvan/go-kernel/auth"
)

func Example() {
	// The middleware, after it has verified the request's credentials:
	ctx := auth.WithPrincipal(context.Background(), auth.Principal{UserID: "u-1", Roles: []string{"editor"}})

	// The handler:
	caller, ok := auth.PrincipalFrom(ctx)
	fmt.Println(ok, caller.UserID, caller.HasRole("editor"), caller.HasRole("admin"))

	_, ok = auth.PrincipalFrom(context.Background())
	fmt.Println(ok)
	// Output:
	// true u-1 true false
	// false
}

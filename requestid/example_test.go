package requestid_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/KucherenkoIvan/go-kernel/requestid"
)

// A plain HTTP handler that takes an id in and passes it on. The routers of
// package httpapi do this by themselves.
func Example() {
	handler := func(w http.ResponseWriter, r *http.Request) {
		ctx := requestid.WithIncoming(r.Context(), r.Header.Get(requestid.Header))

		next, _ := http.NewRequestWithContext(ctx, "GET", "https://stock.example.net/", nil)
		next.Header.Set(requestid.Header, requestid.From(ctx))
		fmt.Println("passed on:", next.Header.Get(requestid.Header))
	}
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set(requestid.Header, "r-1")
	handler(httptest.NewRecorder(), request)

	fmt.Println(requestid.From(context.Background()) == "")
	fmt.Println(len(requestid.From(requestid.Ensure(context.Background()))))
	// Output:
	// passed on: r-1
	// true
	// 36
}

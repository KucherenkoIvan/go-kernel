package httpapi_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/httpapi"
)

type orderNotFoundError struct{ ddd.DomainError }

func (*orderNotFoundError) Error() string { return "order_not_found" }

func Example() {
	gin.SetMode(gin.ReleaseMode)
	r := httpapi.NewRouter(httpapi.WithErrorStatus("order_not_found", http.StatusNotFound))
	r.GET("/orders/:id", func(c *gin.Context) {
		if c.Param("id") != "7" {
			httpapi.Fail(c, &orderNotFoundError{})
			return
		}
		c.JSON(http.StatusOK, gin.H{"id": "7"})
	})
	// In a service: err := httpapi.Run(ctx, r, ":8080")

	for _, path := range []string{"/orders/7", "/orders/8"} {
		request := httptest.NewRequest("GET", path, nil)
		request.Header.Set("X-Request-Id", "r-1")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, request)
		fmt.Println(w.Code, w.Body)
	}
	// Output:
	// 200 {"id":"7"}
	// 404 {"error":{"code":"order_not_found","requestId":"r-1"}}
}

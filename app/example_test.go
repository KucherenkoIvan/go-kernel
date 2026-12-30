package app_test

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/KucherenkoIvan/go-kernel/app"
)

// A worker that uses a database. The database is registered first, so it is
// closed last.
func ExampleRunWith() {
	ctx, cancel := context.WithCancel(context.Background())

	err := app.RunWith(ctx, app.Options{Logger: slog.New(slog.DiscardHandler)},
		app.Adapter{Name: "database", Close: func(context.Context) error {
			fmt.Println("database closed")
			return nil
		}},
		app.Adapter{Name: "worker", Run: func(ctx context.Context) error {
			fmt.Println("worker runs")
			cancel() // stands in for a SIGTERM
			<-ctx.Done()
			fmt.Println("worker stopped")
			return nil
		}},
	)
	fmt.Println("error:", err)
	// Output:
	// worker runs
	// worker stopped
	// database closed
	// error: <nil>
}

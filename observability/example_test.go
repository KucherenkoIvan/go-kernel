package observability_test

import (
	"log"
	"log/slog"
	"os"

	"github.com/KucherenkoIvan/go-kernel/observability"
)

// A program that reads the level from its own configuration.
func ExampleNewLoggerWith() {
	level, err := observability.ParseLevel("warn")
	if err != nil {
		log.Fatal(err)
	}
	logger, err := observability.NewLoggerWith("shop", observability.Options{
		Writer: withoutTime{},
		Level:  level,
		Format: "text",
	})
	if err != nil {
		log.Fatal(err)
	}
	logger.Info("not shown")
	logger.Warn("stock is low", slog.Int("left", 3))
	// Output: level=WARN msg="stock is low" service=shop left=3
}

// withoutTime cuts the time off a line, for the example's output to be the
// same on every run.
type withoutTime struct{}

func (withoutTime) Write(line []byte) (int, error) {
	for i, b := range line {
		if b == ' ' {
			_, err := os.Stdout.Write(line[i+1:])
			return len(line), err
		}
	}
	return len(line), nil
}

// Package observability makes a service's logger: a [slog.Logger] whose level
// and format come from the environment, with the service's name on every line.
//
// [NewLogger] is for a service that logs to standard output. [NewLoggerWith] lets
// the program choose the destination, the level and the format. The package has
// no metrics and no tracing, and never changes the default logger by itself.
//
// The environment is read once, when a logger is made. The loggers may be used
// from several goroutines; a line is one Write call, and the calls of one logger don't overlap.
// The zero [Options] are NewLogger's behavior. The two errors, an unknown format
// and an unknown level name, have no type to check for.
//
// The module is at v0: a minor version may change this API.
package observability

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

// NewLogger builds the service logger, configured from the environment:
//
//	LOG_LEVEL:  debug | info | warn | error   (default info)
//	LOG_FORMAT: json | text                   (default json)
//
// Every line carries a "service" attribute and goes to stdout. Set it as the
// process default in main() so the other packages of this module (app, events, ...) log through
// it too:
//
//	logger := observability.NewLogger("myservice")
//	slog.SetDefault(logger)
func NewLogger(service string) *slog.Logger {
	logger, _ := NewLoggerWith(service, Options{}) // zero Options cannot fail
	return logger
}

// Options chooses where and how NewLoggerWith logs. Every zero field keeps
// NewLogger's behavior for that field.
type Options struct {
	// Writer receives the log lines; nil is os.Stdout. Compose destinations
	// with io.MultiWriter.
	Writer io.Writer
	// Level is the minimum level; nil reads LOG_LEVEL (default info). When
	// set, the environment is not consulted — pass a *slog.LevelVar to change
	// the level at runtime.
	Level slog.Leveler
	// Format is "json" or "text", case-insensitive; empty reads LOG_FORMAT
	// (default json). Any other value is an error.
	Format string
}

// NewLoggerWith is NewLogger with the destination, level and format chosen
// by the caller. Its only error is an unknown Options.Format; an unknown
// LOG_FORMAT or LOG_LEVEL in the environment falls back to the default, as
// in NewLogger.
func NewLoggerWith(service string, opts Options) (*slog.Logger, error) {
	text := strings.EqualFold(os.Getenv("LOG_FORMAT"), "text")
	if opts.Format != "" {
		switch strings.ToLower(opts.Format) {
		case "json":
			text = false
		case "text":
			text = true
		default:
			return nil, fmt.Errorf("observability: unknown log format %q (want json or text)", opts.Format)
		}
	}

	w := opts.Writer
	if w == nil {
		w = os.Stdout
	}
	level := opts.Level
	if level == nil {
		level = envLevel(os.Getenv("LOG_LEVEL"))
	}
	hopts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	if text {
		handler = slog.NewTextHandler(w, hopts)
	} else {
		handler = slog.NewJSONHandler(w, hopts)
	}
	return slog.New(handler).With("service", service), nil
}

// ParseLevel is the level a name stands for: debug, info, warn or error, in
// any case. An empty name is info, the default. Any other name is an error,
// returned with info as the level. These are the names LOG_LEVEL takes. Use
// it for a level that comes from a flag or a config field, where a mistyped
// name should stop the start instead of logging at info:
//
//	level, err := observability.ParseLevel(cfg.LogLevel)
//	if err != nil {
//		return err
//	}
//	logger, err := observability.NewLoggerWith("myservice", observability.Options{Level: level})
func ParseLevel(name string) (slog.Level, error) {
	switch strings.ToLower(name) {
	case "debug":
		return slog.LevelDebug, nil
	case "", "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return slog.LevelInfo, fmt.Errorf("observability: unknown log level %q (want debug, info, warn or error)", name)
}

// envLevel is LOG_LEVEL's value read the forgiving way: an unknown name is
// info, so a typo in the environment never keeps a service from starting.
func envLevel(raw string) slog.Level {
	level, _ := ParseLevel(raw)
	return level
}

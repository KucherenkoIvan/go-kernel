package grpckit

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"google.golang.org/grpc/grpclog"
)

// SetLibraryLogger sends the gRPC library's own log (connection failures,
// transport errors, what it says about a misbehaving peer) to logger. Left
// alone, the library writes its errors to stderr as plain text lines, past
// the service's logger and its format, and drops the rest.
//
// The library's errors are logged at error; its info and warning lines at
// debug with a "severity" attribute, so at the info level the log holds
// what the library printed before and nothing more. Every line carries
// component=grpc.
//
// It replaces a process-wide setting that is not safe to change once gRPC
// runs: call it once in main, before the first server or connection.
func SetLibraryLogger(logger *slog.Logger) {
	grpclog.SetLoggerV2(libraryLogger{log: logger.With("component", "grpc")})
}

// libraryLogger is a grpclog.LoggerV2 over slog.
type libraryLogger struct{ log *slog.Logger }

func (l libraryLogger) Info(args ...any)                 { l.quiet("info", fmt.Sprint, args) }
func (l libraryLogger) Infoln(args ...any)               { l.quiet("info", fmt.Sprintln, args) }
func (l libraryLogger) Infof(format string, args ...any) { l.quiet("info", sprintf(format), args) }
func (l libraryLogger) Warning(args ...any)              { l.quiet("warning", fmt.Sprint, args) }
func (l libraryLogger) Warningln(args ...any)            { l.quiet("warning", fmt.Sprintln, args) }
func (l libraryLogger) Warningf(format string, args ...any) {
	l.quiet("warning", sprintf(format), args)
}
func (l libraryLogger) Error(args ...any)   { l.log.Error(line(fmt.Sprint(args...))) }
func (l libraryLogger) Errorln(args ...any) { l.log.Error(line(fmt.Sprintln(args...))) }
func (l libraryLogger) Errorf(format string, args ...any) {
	l.log.Error(line(fmt.Sprintf(format, args...)))
}

// The Fatal methods only log: grpclog exits the process itself after
// calling them.
func (l libraryLogger) Fatal(args ...any)                 { l.Error(args...) }
func (l libraryLogger) Fatalln(args ...any)               { l.Errorln(args...) }
func (l libraryLogger) Fatalf(format string, args ...any) { l.Errorf(format, args...) }

// V is the library's verbosity: 0, its default.
func (libraryLogger) V(level int) bool { return level <= 0 }

// quiet logs an info or warning line at debug. The library logs these on
// every connection state change, so nothing is formatted while debug is
// off.
func (l libraryLogger) quiet(severity string, format func(...any) string, args []any) {
	if !l.log.Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	l.log.Debug(line(format(args...)), "severity", severity)
}

func sprintf(format string) func(...any) string {
	return func(args ...any) string { return fmt.Sprintf(format, args...) }
}

// line is a message without the newline the library ends some of them with.
func line(msg string) string { return strings.TrimRight(msg, "\n") }

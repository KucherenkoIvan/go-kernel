package grpckit

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"google.golang.org/grpc/grpclog"
)

// SetGRPCLogger sends grpc-go's own log (connection failures, transport
// errors, what it says about a misbehaving peer) to logger. Left alone,
// grpc-go writes its errors to stderr as plain text lines, past the
// service's logger and its format, and drops the rest.
//
// grpc-go's errors are logged at error; its info and warning lines at debug
// with a "severity" attribute, so at the info level the log holds what
// grpc-go printed before and nothing more. Every line carries library=grpc.
//
// This is not WithLogger, which is where a server logs its own handlers'
// errors. It replaces a process-wide setting of grpc-go (grpclog.SetLoggerV2)
// that is not safe to change once gRPC runs: call it once in main, before
// the first server or connection.
func SetGRPCLogger(logger *slog.Logger) {
	grpclog.SetLoggerV2(grpcLogger{log: logger.With("library", "grpc")})
}

// grpcLogger is a grpclog.LoggerV2 over slog.
type grpcLogger struct{ log *slog.Logger }

func (l grpcLogger) Info(args ...any)                 { l.quiet("info", fmt.Sprint, args) }
func (l grpcLogger) Infoln(args ...any)               { l.quiet("info", fmt.Sprintln, args) }
func (l grpcLogger) Infof(format string, args ...any) { l.quiet("info", sprintf(format), args) }
func (l grpcLogger) Warning(args ...any)              { l.quiet("warning", fmt.Sprint, args) }
func (l grpcLogger) Warningln(args ...any)            { l.quiet("warning", fmt.Sprintln, args) }
func (l grpcLogger) Warningf(format string, args ...any) {
	l.quiet("warning", sprintf(format), args)
}
func (l grpcLogger) Error(args ...any)   { l.log.Error(line(fmt.Sprint(args...))) }
func (l grpcLogger) Errorln(args ...any) { l.log.Error(line(fmt.Sprintln(args...))) }
func (l grpcLogger) Errorf(format string, args ...any) {
	l.log.Error(line(fmt.Sprintf(format, args...)))
}

// The Fatal methods only log: grpclog exits the process itself after
// calling them.
func (l grpcLogger) Fatal(args ...any)                 { l.Error(args...) }
func (l grpcLogger) Fatalln(args ...any)               { l.Errorln(args...) }
func (l grpcLogger) Fatalf(format string, args ...any) { l.Errorf(format, args...) }

// V is grpc-go's verbosity: 0, its default.
func (grpcLogger) V(level int) bool { return level <= 0 }

// quiet logs an info or warning line at debug. grpc-go logs these on every
// connection state change, so while debug is off the line is not built.
func (l grpcLogger) quiet(severity string, format func(...any) string, args []any) {
	if !l.log.Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	l.log.Debug(line(format(args...)), "severity", severity)
}

func sprintf(format string) func(...any) string {
	return func(args ...any) string { return fmt.Sprintf(format, args...) }
}

// line is a message without the newline grpc-go ends some of them with.
func line(msg string) string { return strings.TrimRight(msg, "\n") }

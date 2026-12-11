package grpckit_test

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"

	"google.golang.org/grpc/grpclog"

	"github.com/KucherenkoIvan/go-kernel/grpckit"
)

// grpcLog is where grpc-go logs for every test of the package.
var grpcLog syncBuffer

// TestMain installs the grpc-go logger before any test starts gRPC, the
// only moment it may be set, and shows grpc-go's errors if a test fails.
func TestMain(m *testing.M) {
	grpckit.SetGRPCLogger(slog.New(slog.NewTextHandler(&grpcLog, &slog.HandlerOptions{Level: slog.LevelDebug})))
	code := m.Run()
	if code != 0 {
		for _, record := range strings.Split(grpcLog.String(), "\n") {
			if strings.Contains(record, "level=ERROR") {
				fmt.Fprintln(os.Stderr, "grpc-go:", record)
			}
		}
	}
	os.Exit(code)
}

func TestSetGRPCLogger_TheLibraryLogsThroughIt(t *testing.T) {
	grpclog.Errorf("probe %d failed", 7)
	grpclog.Warningln("probe", "warned")
	grpclog.Info("probe informed")
	// How grpc-go's own packages log: a component logger, which goes
	// through the depth variants.
	grpclog.Component("probe").Warningf("dial %s failed", "10.0.0.5")

	got := grpcLog.String()
	for _, want := range []string{
		`level=ERROR msg="probe 7 failed" library=grpc`,
		`level=DEBUG msg="probe warned" library=grpc severity=warning`,
		`level=DEBUG msg="probe informed" library=grpc severity=info`,
		`level=DEBUG msg="[probe] dial 10.0.0.5 failed" library=grpc severity=warning`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the log has no line %q:\n%s", want, got)
		}
	}
}

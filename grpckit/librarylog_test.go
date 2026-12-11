package grpckit

import (
	"bytes"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc/grpclog"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// libraryLog is where the gRPC library logs for every test of the package.
var libraryLog lockedBuffer

// TestMain installs the library logger before any test starts gRPC, the
// only moment it may be set.
func TestMain(m *testing.M) {
	SetLibraryLogger(slog.New(slog.NewTextHandler(&libraryLog, &slog.HandlerOptions{Level: slog.LevelDebug})))
	os.Exit(m.Run())
}

func TestSetLibraryLogger_TheLibraryLogsThroughIt(t *testing.T) {
	grpclog.Errorf("probe %d failed", 7)
	grpclog.Warningln("probe", "warned")
	grpclog.Info("probe informed")

	got := libraryLog.String()
	for _, want := range []string{
		`level=ERROR msg="probe 7 failed" component=grpc`,
		`level=DEBUG msg="probe warned" component=grpc severity=warning`,
		`level=DEBUG msg="probe informed" component=grpc severity=info`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the log has no line %q:\n%s", want, got)
		}
	}
}

func TestLibraryLogger_AtInfoOnlyTheLibrarysErrorsShow(t *testing.T) {
	var out bytes.Buffer
	l := libraryLogger{log: slog.New(slog.NewTextHandler(&out, nil))}

	formatted := false
	l.Info(formatProbe{&formatted})
	l.Warningf("warned %v", formatProbe{&formatted})
	l.Infoln("informed")
	if out.Len() != 0 {
		t.Errorf("info and warning lines at the info level:\n%s", out.String())
	}
	if formatted {
		t.Error("a line nobody reads was formatted")
	}

	l.Errorln("transport", "broke")
	l.Fatalf("cannot %s", "go on")
	got := out.String()
	if !strings.Contains(got, `level=ERROR msg="transport broke"`) || !strings.Contains(got, `level=ERROR msg="cannot go on"`) {
		t.Errorf("errors missing:\n%s", got)
	}
}

// formatProbe records that it was formatted.
type formatProbe struct{ formatted *bool }

func (p formatProbe) String() string {
	*p.formatted = true
	return "probe"
}

func TestLibraryLogger_VerbosityStaysAtTheLibrarysDefault(t *testing.T) {
	l := libraryLogger{log: slog.Default()}
	if !l.V(0) || l.V(1) || l.V(2) {
		t.Errorf("V(0)=%v V(1)=%v V(2)=%v, want true false false", l.V(0), l.V(1), l.V(2))
	}
}

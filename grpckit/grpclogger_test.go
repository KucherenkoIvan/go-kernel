package grpckit

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestGRPCLogger_AtInfoOnlyErrorsShow(t *testing.T) {
	var out bytes.Buffer
	l := grpcLogger{log: slog.New(slog.NewTextHandler(&out, nil))}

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

// The three ways grpc-go builds a line: Sprint, Sprintln (words joined by
// spaces, the newline dropped) and Sprintf.
func TestGRPCLogger_FormatsLikeTheLibrary(t *testing.T) {
	var out bytes.Buffer
	l := grpcLogger{log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}

	l.Info("a", "b")
	l.Infoln("c", "d")
	l.Infof("%s-%s", "e", "f")
	l.Warning("g", "h")
	l.Warningln("i", "j")
	l.Warningf("%s-%s", "k", "l")
	l.Error("m", "n")
	l.Errorln("o", "p")
	l.Errorf("%s-%s", "q", "r")

	got := out.String()
	for _, want := range []string{
		`level=DEBUG msg=ab severity=info`,
		`level=DEBUG msg="c d" severity=info`,
		`level=DEBUG msg=e-f severity=info`,
		`level=DEBUG msg=gh severity=warning`,
		`level=DEBUG msg="i j" severity=warning`,
		`level=DEBUG msg=k-l severity=warning`,
		`level=ERROR msg=mn`,
		`level=ERROR msg="o p"`,
		`level=ERROR msg=q-r`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no line %q in:\n%s", want, got)
		}
	}
}

func TestGRPCLogger_VerbosityStaysAtTheDefault(t *testing.T) {
	l := grpcLogger{log: slog.Default()}
	if !l.V(0) || l.V(1) || l.V(2) {
		t.Errorf("V(0)=%v V(1)=%v V(2)=%v, want true false false", l.V(0), l.V(1), l.V(2))
	}
}

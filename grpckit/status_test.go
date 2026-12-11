package grpckit

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"strings"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/KucherenkoIvan/go-kernel/ddd"
)

func metadataOf(t *testing.T, st *status.Status) (map[string]string, bool) {
	t.Helper()
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info.Metadata, true
		}
	}
	return nil, false
}

// wireSize is what the two trailers of st take, built the way grpc-go
// builds them, not the way trailerSize estimates them.
func wireSize(t *testing.T, st *status.Status, encodedMessage string) int {
	t.Helper()
	raw, err := proto.Marshal(st.Proto())
	if err != nil {
		t.Fatal(err)
	}
	return len(base64.RawStdEncoding.EncodeToString(raw)) + len(encodedMessage)
}

// The limit is on what a peer measures. One value is grown byte by byte
// across it: a status that takes exactly the limit is sent whole, one byte
// more and the details stay behind.
func TestDomainStatus_LimitIsOnTheTrailers(t *testing.T) {
	const code = "quota_exceeded" // printable ASCII: grpc-message is the code itself
	atTheLimit, over := false, false
	for n := 4400; n <= 4700; n++ {
		st, detailsProblem, codeProblem := domainStatus(code, map[string]string{"dump": strings.Repeat("x", n)}, codes.ResourceExhausted)
		if codeProblem != "" {
			t.Fatalf("n=%d: code problem %q", n, codeProblem)
		}
		metadata, hasInfo := metadataOf(t, st)
		if !hasInfo {
			t.Fatalf("n=%d: no ErrorInfo, the client would lose the code", n)
		}
		size := wireSize(t, st, code)
		if detailsProblem == "" {
			if size > maxTrailerSize || len(metadata["dump"]) != n {
				t.Fatalf("n=%d: sent %d bytes of trailers with %d of the value", n, size, len(metadata["dump"]))
			}
			atTheLimit = atTheLimit || size == maxTrailerSize
			continue
		}
		over = true
		if len(metadata) != 0 || !strings.Contains(detailsProblem, "over the limit") {
			t.Fatalf("n=%d: problem %q with %d details sent", n, detailsProblem, len(metadata))
		}
		// With the details it would have been over, by this test's count.
		full, _ := status.New(codes.ResourceExhausted, code).WithDetails(&errdetails.ErrorInfo{
			Reason: code, Domain: errorInfoDomain, Metadata: map[string]string{"dump": strings.Repeat("x", n)},
		})
		if got := wireSize(t, full, code); got <= maxTrailerSize {
			t.Fatalf("n=%d: details of a status of %d bytes were left out", n, got)
		}
	}
	if !atTheLimit || !over {
		t.Fatalf("the range did not cross the limit: exactly at it %v, over it %v", atTheLimit, over)
	}
}

// Many small entries cost more on the wire than their bytes: 1024 two-byte
// keys are 2 KiB of keys and 8 KiB of protobuf.
func TestDomainStatus_EntriesCostMoreThanTheirBytes(t *testing.T) {
	many := make(map[string]string, 1024)
	for i := range 1024 {
		many[string([]byte{'a' + byte(i%26), 'a' + byte(i/26)})] = ""
	}
	st, detailsProblem, _ := domainStatus("quota_exceeded", many, codes.ResourceExhausted)
	if metadata, _ := metadataOf(t, st); detailsProblem == "" || len(metadata) != 0 {
		t.Errorf("%d tiny entries were sent in a status of %d bytes", len(many), proto.Size(st.Proto()))
	}
}

// A code outside printable ASCII is sent three times over in grpc-message
// (%XX per byte), on top of twice in the status.
func TestDomainStatus_ANonASCIICodeCountsAtItsEncodedLength(t *testing.T) {
	code := strings.Repeat("я", 700) // 1400 bytes, 4200 in grpc-message
	if got := messageSize(code); got != 4200 {
		t.Fatalf("messageSize = %d, want 4200", got)
	}
	if got := messageSize("a b~%\n\xff"); got != 4+3+3+9 {
		t.Errorf("messageSize of mixed bytes = %d, want %d", got, 4+3+3+9)
	}

	st, detailsProblem, codeProblem := domainStatus(code, map[string]string{"k": strings.Repeat("x", 1200)}, codes.ResourceExhausted)
	if metadata, hasInfo := metadataOf(t, st); detailsProblem == "" || !hasInfo || len(metadata) != 0 {
		t.Errorf("details sent with a status that takes %d bytes of trailers", trailerSize(st))
	}
	if codeProblem == "" {
		t.Errorf("no word that the code alone takes %d bytes of trailers", trailerSize(st))
	}
}

// A code so long that the status is over the limit without any details
// still goes out with its ErrorInfo, and the caller is told.
func TestDomainStatus_ACodeTooLongOnItsOwnIsReported(t *testing.T) {
	code := strings.Repeat("c", 3000)
	st, detailsProblem, codeProblem := domainStatus(code, nil, codes.ResourceExhausted)
	if _, hasInfo := metadataOf(t, st); !hasInfo || detailsProblem != "" || !strings.Contains(codeProblem, "for the code alone") {
		t.Errorf("ErrorInfo %v, details problem %q, code problem %q", hasInfo, detailsProblem, codeProblem)
	}
}

func TestDomainStatus_DetailsThatAreNotUTF8AreLeftOut(t *testing.T) {
	for name, details := range map[string]map[string]string{
		"value": {"key": "\xff\xfe"},
		"key":   {"\xff": "value"},
	} {
		st, detailsProblem, codeProblem := domainStatus("quota_exceeded", details, codes.ResourceExhausted)
		metadata, hasInfo := metadataOf(t, st)
		if codeProblem != "" || detailsProblem != "not valid UTF-8" || !hasInfo || len(metadata) != 0 {
			t.Errorf("%s: details problem %q, code problem %q, ErrorInfo %v with %v", name, detailsProblem, codeProblem, hasInfo, metadata)
		}
	}
}

// A code that cannot be encoded leaves a plain status; the caller is told.
func TestDomainStatus_ACodeThatIsNotUTF8IsReported(t *testing.T) {
	st, _, codeProblem := domainStatus("bad_\xff", map[string]string{"limit": "10"}, codes.ResourceExhausted)
	if !strings.Contains(codeProblem, "plain status") {
		t.Fatalf("code problem = %q", codeProblem)
	}
	if st.Code() != codes.ResourceExhausted || len(st.Details()) != 0 {
		t.Errorf("status = %v with %d details, want the mapped code and none", st.Code(), len(st.Details()))
	}
}

type detailedError struct {
	ddd.DomainError
	code    string
	details map[string]string
}

func (e *detailedError) Error() string                   { return e.code }
func (e *detailedError) ErrorDetails() map[string]string { return e.details }

// Whatever becomes of a domain error's details and code, the call fails
// with the mapped status and the log gets one record that says what
// happened.
func TestHandlerError_DomainErrorOutcomesLogOneRecordEach(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		level, msg  string
		wantDetails bool
		wantInfo    bool
	}{
		{"details sent", &detailedError{code: "quota_exceeded", details: map[string]string{"limit": "10"}}, "DEBUG", "domain error", true, true},
		{"no details", &detailedError{code: "quota_exceeded"}, "DEBUG", "domain error", false, true},
		{"details too large", &detailedError{code: "quota_exceeded", details: map[string]string{"dump": strings.Repeat("x", 8000)}}, "WARN", "domain error details not sent", false, true},
		{"details not UTF-8", &detailedError{code: "quota_exceeded", details: map[string]string{"k": "\xff"}}, "WARN", "domain error details not sent", false, true},
		{"code not UTF-8", &detailedError{code: "bad_\xff", details: map[string]string{"limit": "10"}}, "WARN", "domain error code not sent as it should be", false, false},
		{"code too long", &detailedError{code: strings.Repeat("c", 3000)}, "WARN", "domain error code not sent as it should be", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

			st := status.Convert(handlerError(context.Background(), log, tt.err, func(string) codes.Code { return codes.ResourceExhausted }))
			if st.Code() != codes.ResourceExhausted {
				t.Errorf("status code = %v, want ResourceExhausted", st.Code())
			}
			metadata, hasInfo := metadataOf(t, st)
			if hasInfo != tt.wantInfo || (len(metadata) > 0) != tt.wantDetails {
				t.Errorf("ErrorInfo %v with %d details, want %v and details %v", hasInfo, len(metadata), tt.wantInfo, tt.wantDetails)
			}

			records := strings.Split(strings.TrimSpace(logs.String()), "\n")
			if len(records) != 1 || !strings.Contains(records[0], "level="+tt.level+` msg="`+tt.msg+`"`) {
				t.Errorf("want one %s record %q, got:\n%s", tt.level, tt.msg, logs.String())
			}
		})
	}
}

func TestWithErrorCode_RefusesOK(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("WithErrorCode took codes.OK: the handler's error would reach the client as a success")
		}
	}()
	WithErrorCode("quota_exceeded", codes.OK)
}

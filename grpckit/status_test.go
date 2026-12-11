package grpckit

import (
	"encoding/base64"
	"strings"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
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

// The limit is on the encoded status, the thing a peer measures, not on
// the bytes of the keys and values.
func TestDomainStatus_LimitIsOnTheEncodedStatus(t *testing.T) {
	// One value grown byte by byte across the limit.
	sent := 0
	for n := maxStatusSize - 200; n <= maxStatusSize; n++ {
		st, problem, err := domainStatus("quota_exceeded", map[string]string{"dump": strings.Repeat("x", n)}, codes.ResourceExhausted)
		if err != nil {
			t.Fatal(err)
		}
		size := proto.Size(st.Proto())
		metadata, hasInfo := metadataOf(t, st)
		if !hasInfo {
			t.Fatalf("n=%d: no ErrorInfo, the client would lose the code", n)
		}
		if problem == "" {
			sent = n
			if size > maxStatusSize || len(metadata["dump"]) != n {
				t.Fatalf("n=%d: sent a status of %d bytes with %d of the value", n, size, len(metadata["dump"]))
			}
			continue
		}
		if len(metadata) != 0 {
			t.Fatalf("n=%d: problem %q, yet the details went out", n, problem)
		}
		if !strings.Contains(problem, "over the limit") {
			t.Fatalf("n=%d: problem = %q", n, problem)
		}
	}
	if sent == 0 || sent == maxStatusSize {
		t.Fatalf("the limit was not crossed in the range: last sent n=%d", sent)
	}

	// The same bytes spent on many small entries cost more on the wire and
	// are refused sooner: 1024 two-byte keys are 2 KiB of keys, 8 KiB encoded.
	many := make(map[string]string, 1024)
	for i := range 1024 {
		many[string([]byte{'a' + byte(i%26), 'a' + byte(i/26)})] = ""
	}
	st, problem, _ := domainStatus("quota_exceeded", many, codes.ResourceExhausted)
	if metadata, _ := metadataOf(t, st); problem == "" || len(metadata) != 0 {
		t.Errorf("%d tiny entries were sent in a status of %d bytes", len(many), proto.Size(st.Proto()))
	}
}

// What is sent fits a peer that takes 8 KiB of headers, with room for the
// other trailers.
func TestDomainStatus_WhatIsSentFitsAnEightKilobyteTrailer(t *testing.T) {
	details := map[string]string{"dump": strings.Repeat("x", maxStatusSize-200)}
	st, problem, err := domainStatus("quota_exceeded", details, codes.ResourceExhausted)
	if err != nil || problem != "" {
		t.Fatalf("problem %q, err %v", problem, err)
	}
	raw, err := proto.Marshal(st.Proto())
	if err != nil {
		t.Fatal(err)
	}
	if trailer := base64.RawStdEncoding.EncodedLen(len(raw)); trailer > 6*1024 {
		t.Errorf("grpc-status-details-bin is %d bytes", trailer)
	}
}

func TestDomainStatus_DetailsThatAreNotUTF8AreLeftOut(t *testing.T) {
	for name, details := range map[string]map[string]string{
		"value": {"key": "\xff\xfe"},
		"key":   {"\xff": "value"},
	} {
		st, problem, err := domainStatus("quota_exceeded", details, codes.ResourceExhausted)
		metadata, hasInfo := metadataOf(t, st)
		if err != nil || problem != "not valid UTF-8" || !hasInfo || len(metadata) != 0 {
			t.Errorf("%s: problem %q, err %v, ErrorInfo %v with %v", name, problem, err, hasInfo, metadata)
		}
	}
}

// A code that cannot be encoded leaves a plain status; the caller is told.
func TestDomainStatus_ACodeThatIsNotUTF8IsReported(t *testing.T) {
	st, _, err := domainStatus("bad_\xff", map[string]string{"limit": "10"}, codes.ResourceExhausted)
	if err == nil {
		t.Fatal("no error for a code that is not valid UTF-8")
	}
	if st.Code() != codes.ResourceExhausted || len(st.Details()) != 0 {
		t.Errorf("status = %v with %d details, want the mapped code and none", st.Code(), len(st.Details()))
	}
}

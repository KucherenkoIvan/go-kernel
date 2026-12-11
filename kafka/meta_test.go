package kafka

import (
	"context"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	eventsexamplev1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/events/example/v1"
)

func TestRecordMeta_CreatedAt(t *testing.T) {
	produced := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	enqueued := produced.Add(-90 * time.Second)

	cases := []struct {
		name   string
		header string
		want   time.Time
	}{
		{"from the header", FormatCreatedAt(enqueued), enqueued},
		{"no header: the record timestamp", "", produced},
		{"unreadable header: the record timestamp", "yesterday", produced},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record := &kgo.Record{Topic: "t", Timestamp: produced}
			if tc.header != "" {
				record.Headers = []kgo.RecordHeader{{Key: HeaderCreatedAt, Value: []byte(tc.header)}}
			}
			if got := recordMeta(record).CreatedAt; !got.Equal(tc.want) {
				t.Fatalf("CreatedAt = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestBuildRaw_StampsCreatedAtUnlessSet(t *testing.T) {
	contract := NewContract[*eventsexamplev1.OrderPlacedEvent]("test.topic")
	msg := &eventsexamplev1.OrderPlacedEvent{OrderId: "o-1"}

	raw, err := buildRaw(context.Background(), contract, msg)
	if err != nil {
		t.Fatal(err)
	}
	stamped, err := time.Parse(time.RFC3339Nano, raw.Headers[HeaderCreatedAt])
	if err != nil || time.Since(stamped) > time.Minute || time.Since(stamped) < 0 {
		t.Fatalf("created-at header %q: err=%v", raw.Headers[HeaderCreatedAt], err)
	}

	raw, err = buildRaw(context.Background(), contract, msg, WithHeader(HeaderCreatedAt, "2026-03-01T12:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	if raw.Headers[HeaderCreatedAt] != "2026-03-01T12:00:00Z" {
		t.Fatalf("the caller's created-at was replaced: %v", raw.Headers)
	}
}

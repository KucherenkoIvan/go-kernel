package kafka_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	eventsexamplev1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/events/example/v1"
	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/internal/testinfra"
	"github.com/KucherenkoIvan/go-kernel/kafka"
	"github.com/KucherenkoIvan/go-kernel/requestid"
)

// Integration tests self-provision Redpanda via testcontainers when
// INTEGRATION=1 (`make integration`), use TEST_KAFKA_BROKERS when set, and
// skip otherwise.
func brokers(t *testing.T) []string {
	t.Helper()
	return testinfra.KafkaBrokers(t)
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// uniqueContract gives each test run its own topic so runs don't interfere.
func uniqueContract(t *testing.T) kafka.Contract[*eventsexamplev1.OrderPlacedEvent] {
	t.Helper()
	return kafka.NewContract[*eventsexamplev1.OrderPlacedEvent](
		fmt.Sprintf("test.order-placed.%s", ddd.NewEntityID()))
}

type received struct {
	mu   sync.Mutex
	msgs []*eventsexamplev1.OrderPlacedEvent
	ids  []string
}

func (r *received) wait(t *testing.T, n int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		if len(r.msgs) >= n {
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d messages", n)
}

func runConsumer(t *testing.T, c *kafka.Consumer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("consumer did not stop")
		}
	})
}

func TestProduceConsume_RoundTrip(t *testing.T) {
	contract := uniqueContract(t)

	producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: brokers(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close(context.Background()) })

	if err := producer.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}

	rec := &received{}
	consumer := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: brokers(t), GroupID: "test-group-" + ddd.NewEntityID(), Logger: discard(),
	})
	kafka.Subscribe(consumer, contract, func(ctx context.Context, msg *eventsexamplev1.OrderPlacedEvent, meta kafka.Meta) error {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		rec.msgs = append(rec.msgs, msg)
		rec.ids = append(rec.ids, requestid.From(ctx))
		return nil
	})

	if err := consumer.Ping(context.Background()); err == nil {
		t.Fatal("Ping must fail before Run starts the consumer")
	}
	runConsumer(t, consumer)

	ctx := requestid.With(context.Background(), "req-kafka-42")
	err = kafka.Send(ctx, producer, contract,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-1", UserId: "u-1", TotalCents: 4200},
		kafka.WithKey("o-1"))
	if err != nil {
		t.Fatal(err)
	}

	rec.wait(t, 1, 30*time.Second)

	if err := consumer.Ping(context.Background()); err != nil {
		t.Fatalf("Ping on a running consumer: %v", err)
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.msgs[0].GetOrderId() != "o-1" || rec.msgs[0].GetTotalCents() != 4200 {
		t.Fatalf("message mismatch: %+v", rec.msgs[0])
	}
	if rec.ids[0] != "req-kafka-42" {
		t.Fatalf("request id not propagated through kafka: %q", rec.ids[0])
	}
}

func TestConsume_RetryUntilSuccess(t *testing.T) {
	contract := uniqueContract(t)

	producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: brokers(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close(context.Background()) })

	var mu sync.Mutex
	attempts := 0
	done := make(chan struct{})

	consumer := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: brokers(t), GroupID: "test-group-" + ddd.NewEntityID(), Logger: discard(),
	})
	kafka.Subscribe(consumer, contract, func(context.Context, *eventsexamplev1.OrderPlacedEvent, kafka.Meta) error {
		mu.Lock()
		defer mu.Unlock()
		attempts++
		if attempts < 3 {
			return errors.New("transient failure")
		}
		close(done)
		return nil
	})
	runConsumer(t, consumer)

	if err := kafka.Send(context.Background(), producer, contract,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-retry"}); err != nil {
		t.Fatal(err)
	}

	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("handler never succeeded")
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3 (same message retried)", attempts)
	}
}

// A shutdown in the middle of a fetched batch: the consumer stops at the
// message in hand and commits what it finished, so the next start continues
// from there instead of redoing the batch.
func TestConsume_ShutdownStopsAndCommitsFinishedWork(t *testing.T) {
	contract := uniqueContract(t)
	group := "test-group-" + ddd.NewEntityID()

	producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: brokers(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close(context.Background()) })

	const total = 5
	for i := 0; i < total; i++ {
		if err := kafka.Send(context.Background(), producer, contract,
			&eventsexamplev1.OrderPlacedEvent{OrderId: fmt.Sprintf("o-%d", i)}, kafka.WithKey("same-key")); err != nil {
			t.Fatal(err)
		}
	}

	// first run: shut down while handling the second message
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var first []string
	consumer := kafka.NewConsumer(kafka.ConsumerConfig{Brokers: brokers(t), GroupID: group, Logger: discard()})
	kafka.Subscribe(consumer, contract, func(_ context.Context, msg *eventsexamplev1.OrderPlacedEvent, _ kafka.Meta) error {
		first = append(first, msg.GetOrderId())
		if len(first) == 2 {
			cancel()
		}
		return nil
	})
	stopped := make(chan error, 1)
	go func() { stopped <- consumer.Run(ctx) }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("consumer did not stop")
	}
	if len(first) != 2 || first[0] != "o-0" || first[1] != "o-1" {
		t.Fatalf("first run handled %v, want [o-0 o-1]: nothing after the shutdown", first)
	}

	// second run, same group: continues after the committed offsets
	var got received
	second := kafka.NewConsumer(kafka.ConsumerConfig{Brokers: brokers(t), GroupID: group, Logger: discard()})
	kafka.Subscribe(second, contract, func(_ context.Context, msg *eventsexamplev1.OrderPlacedEvent, _ kafka.Meta) error {
		got.mu.Lock()
		defer got.mu.Unlock()
		got.msgs = append(got.msgs, msg)
		return nil
	})
	runConsumer(t, second)
	got.wait(t, total-2, 60*time.Second)

	got.mu.Lock()
	defer got.mu.Unlock()
	if got.msgs[0].GetOrderId() != "o-2" {
		t.Fatalf("second run started at %s, want o-2: the finished work was not committed", got.msgs[0].GetOrderId())
	}
}

// readTopic reads n raw records from the start of a topic, with a plain
// client: the dead-letter tests look at headers and at payloads no contract
// decodes.
func readTopic(t *testing.T, topic string, n int) []*kgo.Record {
	t.Helper()
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers(t)...),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var records []*kgo.Record
	for len(records) < n {
		fetches := client.PollFetches(ctx)
		if ctx.Err() != nil {
			t.Fatalf("topic %s: got %d records, want %d", topic, len(records), n)
		}
		records = append(records, fetches.Records()...)
	}
	return records
}

func header(record *kgo.Record, key string) string {
	for _, h := range record.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

func TestConsume_DeadLettersAfterMaxAttempts(t *testing.T) {
	kafka.SetRetryBase(t, 10*time.Millisecond)
	contract := uniqueContract(t)
	group := "test-group-" + ddd.NewEntityID()

	producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: brokers(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close(context.Background()) })

	var mu sync.Mutex
	attempts := map[string]int{}
	handledGood := make(chan struct{})
	consumer := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: brokers(t), GroupID: group, Logger: discard(),
		DeadLetter: &kafka.DeadLetter{Producer: producer, MaxAttempts: 2},
	})
	kafka.Subscribe(consumer, contract, func(_ context.Context, msg *eventsexamplev1.OrderPlacedEvent, _ kafka.Meta) error {
		mu.Lock()
		defer mu.Unlock()
		attempts[msg.GetOrderId()]++
		if msg.GetOrderId() == "o-bad" {
			return errors.New("cannot apply " + strings.Repeat("x", 2000))
		}
		close(handledGood)
		return nil
	})
	runConsumer(t, consumer)

	ctx := requestid.With(context.Background(), "req-dead-1")
	if err := kafka.Send(ctx, producer, contract,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-bad", TotalCents: 7}, kafka.WithKey("k-1")); err != nil {
		t.Fatal(err)
	}
	if err := kafka.Send(ctx, producer, contract,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-good"}, kafka.WithKey("k-1")); err != nil {
		t.Fatal(err)
	}

	select {
	case <-handledGood:
	case <-time.After(60 * time.Second):
		t.Fatal("the message after the failing one was never handled")
	}
	mu.Lock()
	if attempts["o-bad"] != 2 {
		t.Fatalf("handler ran %d times on the failing message, want MaxAttempts = 2", attempts["o-bad"])
	}
	mu.Unlock()

	dead := readTopic(t, contract.Topic+".dlq", 1)[0]
	msg, err := kafka.Decode(contract, dead.Value)
	if err != nil || msg.GetOrderId() != "o-bad" || msg.GetTotalCents() != 7 {
		t.Fatalf("dead-lettered payload: %+v err=%v", msg, err)
	}
	if string(dead.Key) != "k-1" {
		t.Fatalf("key = %q, want k-1", dead.Key)
	}
	want := map[string]string{
		kafka.HeaderDeadLetterTopic:     contract.Topic,
		kafka.HeaderDeadLetterPartition: "0",
		kafka.HeaderDeadLetterOffset:    "0",
		kafka.HeaderDeadLetterGroup:     group,
		kafka.HeaderDeadLetterReason:    kafka.DeadLetterHandlerFailed,
		kafka.HeaderDeadLetterAttempts:  "2",
		requestid.Header:                "req-dead-1",
	}
	for key, value := range want {
		if got := header(dead, key); got != value {
			t.Errorf("header %s = %q, want %q", key, got, value)
		}
	}
	if text := header(dead, kafka.HeaderDeadLetterError); !strings.HasPrefix(text, "cannot apply") || len(text) != 1024 {
		t.Errorf("error header: %d bytes, %q...", len(text), text[:min(len(text), 20)])
	}
	if _, err := time.Parse(time.RFC3339Nano, header(dead, kafka.HeaderDeadLetterAt)); err != nil {
		t.Errorf("moved-at header: %v", err)
	}
}

func TestConsume_DeadLettersUndecodablePayloadAtOnce(t *testing.T) {
	contract := uniqueContract(t)

	producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: brokers(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close(context.Background()) })

	handled := make(chan string, 1)
	consumer := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: brokers(t), GroupID: "test-group-" + ddd.NewEntityID(), Logger: discard(),
		DeadLetter: &kafka.DeadLetter{Producer: producer, MaxInARow: 1},
	})
	kafka.Subscribe(consumer, contract, func(_ context.Context, msg *eventsexamplev1.OrderPlacedEvent, _ kafka.Meta) error {
		handled <- msg.GetOrderId()
		return nil
	})
	runConsumer(t, consumer)

	garbage := []byte{0xff, 0xff, 0xff, 0xff}
	if err := producer.SendRaw(context.Background(), kafka.RawMessage{Topic: contract.Topic, Payload: garbage}); err != nil {
		t.Fatal(err)
	}
	if err := kafka.Send(context.Background(), producer, contract,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-next"}); err != nil {
		t.Fatal(err)
	}

	// MaxInARow is 1, and the consumer still goes on: a payload that cannot
	// be decoded does not count as a failed handler
	select {
	case id := <-handled:
		if id != "o-next" {
			t.Fatalf("handled %q, want o-next", id)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the message after the undecodable one was never handled")
	}

	dead := readTopic(t, contract.Topic+".dlq", 1)[0]
	if string(dead.Value) != string(garbage) {
		t.Fatalf("payload = %x, want the original bytes", dead.Value)
	}
	if got := header(dead, kafka.HeaderDeadLetterReason); got != kafka.DeadLetterUndecodable {
		t.Fatalf("reason = %q", got)
	}
	if got := header(dead, kafka.HeaderDeadLetterAttempts); got != "0" {
		t.Fatalf("attempts = %q, want 0: the handler never ran", got)
	}
}

// Failures in a row mean a broken dependency: the consumer stops before the
// whole topic lands in the dead-letter topic, and the message it stopped at
// is still there for the next start.
func TestConsume_StopsAfterFailuresInARow(t *testing.T) {
	kafka.SetRetryBase(t, 10*time.Millisecond)
	contract := uniqueContract(t)
	group := "test-group-" + ddd.NewEntityID()

	producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: brokers(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close(context.Background()) })

	const total = 5
	for i := 0; i < total; i++ {
		if err := kafka.Send(context.Background(), producer, contract,
			&eventsexamplev1.OrderPlacedEvent{OrderId: fmt.Sprintf("o-%d", i)}, kafka.WithKey("same-key")); err != nil {
			t.Fatal(err)
		}
	}

	broken := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: brokers(t), GroupID: group, Logger: discard(),
		DeadLetter: &kafka.DeadLetter{Producer: producer, MaxAttempts: 1, MaxInARow: 3},
	})
	kafka.Subscribe(broken, contract, func(context.Context, *eventsexamplev1.OrderPlacedEvent, kafka.Meta) error {
		return errors.New("database is down")
	})
	stopped := make(chan error, 1)
	go func() { stopped <- broken.Run(context.Background()) }()
	select {
	case err := <-stopped:
		if err == nil || !strings.Contains(err.Error(), "3 messages in a row") {
			t.Fatalf("Run returned %v, want the failures-in-a-row error", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the consumer did not stop")
	}

	dead := readTopic(t, contract.Topic+".dlq", 2)
	for i, record := range dead {
		msg, err := kafka.Decode(contract, record.Value)
		if err != nil || msg.GetOrderId() != fmt.Sprintf("o-%d", i) {
			t.Fatalf("dead letter %d: %+v err=%v", i, msg, err)
		}
	}

	// the dependency is back: the same group continues at the third message
	var got received
	healthy := kafka.NewConsumer(kafka.ConsumerConfig{Brokers: brokers(t), GroupID: group, Logger: discard()})
	kafka.Subscribe(healthy, contract, func(_ context.Context, msg *eventsexamplev1.OrderPlacedEvent, _ kafka.Meta) error {
		got.mu.Lock()
		defer got.mu.Unlock()
		got.msgs = append(got.msgs, msg)
		return nil
	})
	runConsumer(t, healthy)
	got.wait(t, total-2, 60*time.Second)

	got.mu.Lock()
	defer got.mu.Unlock()
	if got.msgs[0].GetOrderId() != "o-2" {
		t.Fatalf("the next start began at %s, want o-2: the message the consumer stopped at was lost",
			got.msgs[0].GetOrderId())
	}
}

// One consumer, two topics, one broken dependency: the successes on the
// healthy topic must not reset the count of the broken one.
func TestConsume_FailuresInARowAreCountedPerTopic(t *testing.T) {
	kafka.SetRetryBase(t, 10*time.Millisecond)
	healthy, broken := uniqueContract(t), uniqueContract(t)

	producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: brokers(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close(context.Background()) })

	handled := make(chan struct{}, 4)
	consumer := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: brokers(t), GroupID: "test-group-" + ddd.NewEntityID(), Logger: discard(),
		DeadLetter: &kafka.DeadLetter{Producer: producer, MaxAttempts: 1, MaxInARow: 2},
	})
	kafka.Subscribe(consumer, healthy, func(context.Context, *eventsexamplev1.OrderPlacedEvent, kafka.Meta) error {
		handled <- struct{}{}
		return nil
	})
	kafka.Subscribe(consumer, broken, func(context.Context, *eventsexamplev1.OrderPlacedEvent, kafka.Meta) error {
		return errors.New("payments database is down")
	})
	stopped := make(chan error, 1)
	go func() { stopped <- consumer.Run(context.Background()) }()

	send := func(c kafka.Contract[*eventsexamplev1.OrderPlacedEvent], id string) {
		t.Helper()
		if err := kafka.Send(context.Background(), producer, c, &eventsexamplev1.OrderPlacedEvent{OrderId: id}); err != nil {
			t.Fatal(err)
		}
	}

	// broken, then healthy, then broken again, each one seen before the next is sent
	send(broken, "b-0")
	readTopic(t, broken.Topic+".dlq", 1)
	send(healthy, "h-0")
	select {
	case <-handled:
	case <-time.After(60 * time.Second):
		t.Fatal("the healthy topic was not consumed")
	}
	send(broken, "b-1")

	select {
	case err := <-stopped:
		if err == nil || !strings.Contains(err.Error(), "2 messages in a row") {
			t.Fatalf("Run returned %v, want the failures-in-a-row error", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the consumer did not stop: a success on another topic reset the count")
	}
}

func TestConsume_ReportsLagFromTheCreationTime(t *testing.T) {
	contract := uniqueContract(t)

	producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: brokers(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close(context.Background()) })

	type observed struct {
		id  string
		lag time.Duration
	}
	lags := make(chan observed, 2)
	consumer := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: brokers(t), GroupID: "test-group-" + ddd.NewEntityID(), Logger: discard(),
		OnHandled: func(_ context.Context, meta kafka.Meta, lag time.Duration) {
			lags <- observed{id: meta.Key, lag: lag}
		},
	})
	kafka.Subscribe(consumer, contract, func(context.Context, *eventsexamplev1.OrderPlacedEvent, kafka.Meta) error {
		return nil
	})
	runConsumer(t, consumer)

	// an event that waited an hour before it was sent, as a row in the outbox would
	if err := kafka.Send(context.Background(), producer, contract,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-old"}, kafka.WithKey("old"),
		kafka.WithHeader(kafka.HeaderCreatedAt, kafka.FormatCreatedAt(time.Now().Add(-time.Hour)))); err != nil {
		t.Fatal(err)
	}
	if err := kafka.Send(context.Background(), producer, contract,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-new"}, kafka.WithKey("new")); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		select {
		case o := <-lags:
			switch {
			case o.id == "old" && (o.lag < time.Hour || o.lag > time.Hour+5*time.Minute):
				t.Errorf("lag of the old event = %s, want about an hour", o.lag)
			case o.id == "new" && (o.lag < 0 || o.lag > 5*time.Minute):
				t.Errorf("lag of the fresh event = %s, want about zero", o.lag)
			}
		case <-time.After(60 * time.Second):
			t.Fatal("OnHandled was not called")
		}
	}
}

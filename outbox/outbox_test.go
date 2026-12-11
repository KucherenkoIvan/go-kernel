package outbox_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"sync"
	"testing"
	"time"

	eventsexamplev1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/events/example/v1"
	"github.com/KucherenkoIvan/go-kernel/contracts/kafkacontracts"
	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/internal/testinfra"
	"github.com/KucherenkoIvan/go-kernel/kafka"
	"github.com/KucherenkoIvan/go-kernel/outbox"
	"github.com/KucherenkoIvan/go-kernel/postgres"
	"github.com/KucherenkoIvan/go-kernel/requestid"
)

// Integration tests self-provision postgres via testinfra (no Kafka needed —
// the relay publishes through a fake producer).
func integrationClient(t *testing.T) *postgres.Client {
	t.Helper()
	c, err := postgres.Connect(context.Background(), testinfra.PostgresURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)

	ctx := context.Background()
	if _, err := c.Resolve(ddd.NoTransaction).Exec(ctx, outbox.MigrationSQL); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Resolve(ddd.NoTransaction).Exec(ctx, `TRUNCATE outbox`); err != nil {
		t.Fatal(err)
	}
	return c
}

type fakeProducer struct {
	mu     sync.Mutex
	sent   []kafka.RawMessage
	failNo int // fail while len(sent) < failNo
}

func (f *fakeProducer) SendRaw(_ context.Context, msgs ...kafka.RawMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) < f.failNo {
		return errors.New("broker unavailable")
	}
	f.sent = append(f.sent, msgs...)
	return nil
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func pendingCount(t *testing.T, c *postgres.Client) int {
	t.Helper()
	var n int
	if err := c.Resolve(ddd.NoTransaction).QueryRow(context.Background(),
		`SELECT count(*) FROM outbox`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEnqueueAndRelay_EndToEnd(t *testing.T) {
	c := integrationClient(t)
	ctx := requestid.With(context.Background(), "req-outbox-1")

	// enqueue two messages atomically with a business tx
	err := c.WithinTx(ctx, func(tx ddd.Transaction) error {
		q := c.Resolve(tx)
		if err := outbox.Enqueue(ctx, q, kafkacontracts.ExampleOrderPlaced,
			&eventsexamplev1.OrderPlacedEvent{OrderId: "o-1", TotalCents: 100},
			outbox.WithKey("o-1"), outbox.WithHeader("x-custom", "v")); err != nil {
			return err
		}
		return outbox.Enqueue(ctx, q, kafkacontracts.ExampleOrderPlaced,
			&eventsexamplev1.OrderPlacedEvent{OrderId: "o-2", TotalCents: 200})
	})
	if err != nil {
		t.Fatal(err)
	}

	producer := &fakeProducer{}
	relay := outbox.NewRelay(c, producer, outbox.RelayConfig{Logger: discard()})

	n, err := relay.RelayOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(producer.sent) != 2 {
		t.Fatalf("published %d / sent %d, want 2", n, len(producer.sent))
	}

	// order preserved, payload/key/headers intact
	first := producer.sent[0]
	if first.Key != "o-1" || first.Topic != kafkacontracts.ExampleOrderPlaced.Topic {
		t.Fatalf("first message: %+v", first)
	}
	if first.Headers["x-custom"] != "v" || first.Headers[requestid.Header] != "req-outbox-1" {
		t.Fatalf("headers lost: %+v", first.Headers)
	}
	// the relay stamps the enqueue time, for the consumer's lag
	createdAt, err := time.Parse(time.RFC3339Nano, first.Headers[kafka.HeaderCreatedAt])
	if err != nil || time.Since(createdAt) > time.Minute || time.Since(createdAt) < -time.Minute {
		t.Fatalf("created-at header %q: err=%v", first.Headers[kafka.HeaderCreatedAt], err)
	}
	if producer.sent[1].Headers[kafka.HeaderCreatedAt] == "" {
		t.Fatal("a row enqueued without headers must still carry the created-at header")
	}
	msg, err := kafka.Decode(kafkacontracts.ExampleOrderPlaced, first.Payload)
	if err != nil || msg.GetOrderId() != "o-1" || msg.GetTotalCents() != 100 {
		t.Fatalf("payload mismatch: %+v err=%v", msg, err)
	}

	// table drained; second run is a no-op
	if pendingCount(t, c) != 0 {
		t.Fatal("outbox not drained")
	}
	if n, _ := relay.RelayOnce(context.Background()); n != 0 {
		t.Fatalf("second run published %d, want 0", n)
	}
}

func TestRelay_RollbackOnPublishFailure(t *testing.T) {
	c := integrationClient(t)
	ctx := context.Background()

	if err := outbox.Enqueue(ctx, c.Resolve(ddd.NoTransaction), kafkacontracts.ExampleOrderPlaced,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-fail"}); err != nil {
		t.Fatal(err)
	}

	producer := &fakeProducer{failNo: 1} // first publish fails
	relay := outbox.NewRelay(c, producer, outbox.RelayConfig{Logger: discard()})

	if _, err := relay.RelayOnce(ctx); err == nil {
		t.Fatal("expected publish failure")
	}
	if pendingCount(t, c) != 1 {
		t.Fatal("row must survive a failed publish (tx rollback)")
	}

	// broker recovers → the same row is delivered (at-least-once)
	producer.failNo = 0
	n, err := relay.RelayOnce(ctx)
	if err != nil || n != 1 {
		t.Fatalf("recovery run: n=%d err=%v", n, err)
	}
	if pendingCount(t, c) != 0 {
		t.Fatal("outbox not drained after recovery")
	}
}

// hungProducer never answers until its context ends — a broker outage.
type hungProducer struct{}

func (hungProducer) SendRaw(ctx context.Context, _ ...kafka.RawMessage) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestRelay_BatchTimeoutEndsAHungPublish(t *testing.T) {
	c := integrationClient(t)
	ctx := context.Background()

	if err := outbox.Enqueue(ctx, c.Resolve(ddd.NoTransaction), kafkacontracts.ExampleOrderPlaced,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-hung"}); err != nil {
		t.Fatal(err)
	}

	relay := outbox.NewRelay(c, hungProducer{}, outbox.RelayConfig{Logger: discard(), BatchTimeout: 200 * time.Millisecond})
	start := time.Now()
	_, err := relay.RelayOnce(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the batch timeout", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("RelayOnce took %s with a 200ms batch timeout", elapsed)
	}
	if pendingCount(t, c) != 1 {
		t.Fatal("row must survive a timed-out publish")
	}

	// broker recovers → the row is published, nothing was skipped
	producer := &fakeProducer{}
	if n, err := outbox.NewRelay(c, producer, outbox.RelayConfig{Logger: discard()}).RelayOnce(ctx); err != nil || n != 1 {
		t.Fatalf("recovery run: n=%d err=%v", n, err)
	}
}

func TestRelay_DrainsMultipleBatches(t *testing.T) {
	c := integrationClient(t)
	ctx := context.Background()

	for i := 0; i < 7; i++ {
		if err := outbox.Enqueue(ctx, c.Resolve(ddd.NoTransaction), kafkacontracts.ExampleOrderPlaced,
			&eventsexamplev1.OrderPlacedEvent{OrderId: "o-batch"}); err != nil {
			t.Fatal(err)
		}
	}

	producer := &fakeProducer{}
	relay := outbox.NewRelay(c, producer, outbox.RelayConfig{BatchSize: 3, Logger: discard()})

	n, err := relay.RelayOnce(ctx)
	if err != nil || n != 7 {
		t.Fatalf("n=%d err=%v, want 7 (3+3+1 across batches)", n, err)
	}
}

func TestPendingStats(t *testing.T) {
	c := integrationClient(t)
	ctx := context.Background()

	relay := outbox.NewRelay(c, &fakeProducer{}, outbox.RelayConfig{Logger: discard()})

	count, age, err := relay.PendingStats(ctx)
	if err != nil || count != 0 || age != nil {
		t.Fatalf("empty stats: count=%d age=%v err=%v", count, age, err)
	}

	_ = outbox.Enqueue(ctx, c.Resolve(ddd.NoTransaction), kafkacontracts.ExampleOrderPlaced,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-stats"})

	count, age, err = relay.PendingStats(ctx)
	if err != nil || count != 1 || age == nil {
		t.Fatalf("stats after enqueue: count=%d age=%v err=%v", count, age, err)
	}
}

// downProducer is a producer whose broker is unreachable until up is set.
type downProducer struct {
	fakeProducer
	up bool
}

func (p *downProducer) Ping(context.Context) error {
	if !p.up {
		return errors.New("no broker answers")
	}
	return nil
}

func TestRelay_SkipsTheIterationWhileTheBrokerIsUnreachable(t *testing.T) {
	c := integrationClient(t)
	ctx := context.Background()

	if err := outbox.Enqueue(ctx, c.Resolve(ddd.NoTransaction), kafkacontracts.ExampleOrderPlaced,
		&eventsexamplev1.OrderPlacedEvent{OrderId: "o-down"}); err != nil {
		t.Fatal(err)
	}

	producer := &downProducer{}
	relay := outbox.NewRelay(c, producer, outbox.RelayConfig{Logger: discard()})

	n, err := relay.RelayOnce(ctx)
	if err == nil || n != 0 {
		t.Fatalf("n=%d err=%v, want an error and nothing relayed", n, err)
	}
	if len(producer.sent) != 0 || pendingCount(t, c) != 1 {
		t.Fatalf("sent %d, pending %d: nothing may be published or removed while the broker is down",
			len(producer.sent), pendingCount(t, c))
	}

	producer.up = true
	if n, err := relay.RelayOnce(ctx); err != nil || n != 1 {
		t.Fatalf("after recovery: n=%d err=%v", n, err)
	}
}

// Messages enqueued back to back in one transaction leave in that order.
func TestRelay_KeepsTheOrderOfOneTransaction(t *testing.T) {
	c := integrationClient(t)
	ctx := context.Background()

	const total = 50
	err := c.WithinTx(ctx, func(tx ddd.Transaction) error {
		for i := 0; i < total; i++ {
			if err := outbox.Enqueue(ctx, c.Resolve(tx), kafkacontracts.ExampleOrderPlaced,
				&eventsexamplev1.OrderPlacedEvent{OrderId: strconv.Itoa(i)}, outbox.WithKey("o-1")); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	producer := &fakeProducer{}
	relay := outbox.NewRelay(c, producer, outbox.RelayConfig{Logger: discard(), BatchSize: 7})
	if n, err := relay.RelayOnce(ctx); err != nil || n != total {
		t.Fatalf("n=%d err=%v", n, err)
	}
	for i, sent := range producer.sent {
		msg, err := kafka.Decode(kafkacontracts.ExampleOrderPlaced, sent.Payload)
		if err != nil {
			t.Fatal(err)
		}
		if msg.GetOrderId() != strconv.Itoa(i) {
			t.Fatalf("message %d is %q: the relay changed the order", i, msg.GetOrderId())
		}
	}
}

// slowProducer records what it is given after a random pause, so relayers
// that publish at the same time interleave.
type slowProducer struct {
	mu    sync.Mutex
	byKey map[string][]int
	count int
}

func (p *slowProducer) SendRaw(_ context.Context, msgs ...kafka.RawMessage) error {
	time.Sleep(time.Duration(rand.IntN(3)) * time.Millisecond)
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, m := range msgs {
		msg, err := kafka.Decode(kafkacontracts.ExampleOrderPlaced, m.Payload)
		if err != nil {
			return err
		}
		n, _ := strconv.Atoi(msg.GetOrderId())
		p.byKey[m.Key] = append(p.byKey[m.Key], n)
		p.count++
	}
	return nil
}

// Several relayers in ModeParallel take disjoint batches and publish at the
// same time. Messages that share a key still leave in the order they were
// enqueued.
func TestRelay_ParallelKeepsOrderPerKey(t *testing.T) {
	c := integrationClient(t)
	ctx := context.Background()

	const total = 300
	keys := []string{"a", "b", "c", "d", ""} // "" is a message without a key
	for i := 0; i < total; i++ {
		var opts []outbox.Option
		if key := keys[i%len(keys)]; key != "" {
			opts = append(opts, outbox.WithKey(key))
		}
		if err := outbox.Enqueue(ctx, c.Resolve(ddd.NoTransaction), kafkacontracts.ExampleOrderPlaced,
			&eventsexamplev1.OrderPlacedEvent{OrderId: strconv.Itoa(i)}, opts...); err != nil {
			t.Fatal(err)
		}
	}

	producer := &slowProducer{byKey: map[string][]int{}}
	deadline := time.Now().Add(30 * time.Second)
	var wg sync.WaitGroup
	for r := 0; r < 3; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			relay := outbox.NewRelay(c, producer, outbox.RelayConfig{
				Logger: discard(), Mode: outbox.ModeParallel, BatchSize: 10,
			})
			for pendingCount(t, c) > 0 && time.Now().Before(deadline) {
				if _, err := relay.RelayOnce(ctx); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()

	if producer.count != total || pendingCount(t, c) != 0 {
		t.Fatalf("published %d of %d, %d still pending", producer.count, total, pendingCount(t, c))
	}
	for _, key := range keys {
		if key == "" {
			continue
		}
		got := producer.byKey[key]
		for i := 1; i < len(got); i++ {
			if got[i] < got[i-1] {
				t.Fatalf("key %q: message %d was published after %d", key, got[i], got[i-1])
			}
		}
	}
}

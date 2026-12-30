package outbox

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/kafka"
	"github.com/KucherenkoIvan/go-kernel/postgres"
)

// RawProducer is what the relay publishes through — *kafka.Producer in
// production, a fake in tests.
//
// A producer that also has Ping(ctx) error, as *kafka.Producer does, is
// pinged before every RelayOnce. While the ping fails the relay fetches
// nothing: a tick during a broker outage costs one ping, not a database
// transaction held open until BatchTimeout.
type RawProducer interface {
	SendRaw(ctx context.Context, msgs ...kafka.RawMessage) error
}

// pingTimeout bounds the broker check before an iteration.
const pingTimeout = 5 * time.Second

// Mode controls overlap-protection between relay iterations (and replicas).
type Mode string

const (
	// ModeSerialized (default): pg_try_advisory_xact_lock elects exactly one
	// relayer per iteration; global ORDER BY seq. Keep it while one
	// relayer's throughput covers the load.
	ModeSerialized Mode = "serialized"
	// ModeParallel: FOR UPDATE SKIP LOCKED — concurrent relayers take
	// disjoint rows. Order holds per topic and key: a relayer leaves a row
	// alone while an earlier row with the same topic and key is in another
	// relayer's hands. Rows with different keys, or with no key, interleave.
	ModeParallel Mode = "parallel"
)

// RelayConfig configures the relay worker.
type RelayConfig struct {
	// Interval between iterations. Default 10s.
	Interval time.Duration
	// BatchSize per fetch. Default 100.
	BatchSize int
	// BatchTimeout bounds one batch: fetch, publish and delete. When Kafka
	// does not answer in time the batch rolls back, the failure is logged
	// and the next tick starts again from the same rows, instead of the
	// relay sitting silent with a transaction open. Default 30s.
	//
	// Keep it above the time a healthy broker needs for a full batch: a
	// batch that always takes longer is never deleted, and the messages
	// Kafka did accept are published again on every tick.
	BatchTimeout time.Duration
	// Mode defaults to ModeSerialized.
	Mode Mode
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// Relay moves rows from the outbox table to Kafka: fetch → produce → delete,
// all in one transaction — either everything is published and deleted, or
// nothing is. A row that cannot be published is never skipped: the relay
// retries it on every tick and publishes nothing after it, since skipping
// would break the order. Wire it as an app.Adapter:
//
//	relay := outbox.NewRelay(db, producer, outbox.RelayConfig{})
//	app.Adapter{Name: "outbox-relay", Run: relay.Run}
type Relay struct {
	db       *postgres.Client
	producer RawProducer
	cfg      RelayConfig
}

// NewRelay makes a relay, which reads the table through db and sends through
// producer. Every zero field of cfg gets its default.
func NewRelay(db *postgres.Client, producer RawProducer, cfg RelayConfig) *Relay {
	if cfg.Interval <= 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 100
	}
	if cfg.BatchTimeout <= 0 {
		cfg.BatchTimeout = 30 * time.Second
	}
	if cfg.Mode == "" {
		cfg.Mode = ModeSerialized
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Relay{db: db, producer: producer, cfg: cfg}
}

// Run relays on the configured interval until ctx is cancelled. Blocks;
// iteration errors are logged, not fatal — the next tick retries.
func (r *Relay) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := r.RelayOnce(ctx); err != nil && ctx.Err() == nil {
				r.cfg.Logger.Error("outbox relay iteration failed", "error", err)
			}
		}
	}
}

// RelayOnce relays batch after batch until one comes back short, and reports
// how many messages were published. In ModeSerialized that drains the
// outbox; in ModeParallel a batch is also short when rows wait for another
// relayer, and those go out on a later call. Exported for tests and manual
// ticks.
func (r *Relay) RelayOnce(ctx context.Context) (int, error) {
	if pinger, ok := r.producer.(interface{ Ping(context.Context) error }); ok {
		pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
		err := pinger.Ping(pingCtx)
		cancel()
		if err != nil {
			return 0, fmt.Errorf("outbox: broker unreachable, nothing relayed: %w", err)
		}
	}

	total := 0
	for {
		n, err := r.relayBatch(ctx)
		total += n
		if err != nil || n < r.cfg.BatchSize {
			return total, err
		}
	}
}

type row struct {
	seq       int64
	msg       kafka.RawMessage
	headers   []byte
	createdAt time.Time
}

const fetchSerialized = `SELECT seq, topic, key, payload, headers, created_at FROM outbox ORDER BY seq LIMIT $1`

// fetchParallel locks a batch other relayers have not taken, then drops every
// keyed row that has an earlier row with the same topic and key outside the
// batch: that row is locked by another relayer, which may still be publishing
// it or may roll back, and publishing past it would break the key's order.
// The dropped rows stay locked until this transaction ends and are picked up
// on a later iteration.
const fetchParallel = `
WITH locked AS (
	SELECT seq, topic, key, payload, headers, created_at FROM outbox
	ORDER BY seq LIMIT $1 FOR UPDATE SKIP LOCKED
)
SELECT seq, topic, key, payload, headers, created_at FROM locked l
WHERE l.key IS NULL OR NOT EXISTS (
	SELECT 1 FROM outbox earlier
	WHERE earlier.topic = l.topic AND earlier.key = l.key AND earlier.seq < l.seq
	  AND earlier.seq NOT IN (SELECT seq FROM locked)
)
ORDER BY seq`

func (r *Relay) relayBatch(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, r.cfg.BatchTimeout)
	defer cancel()

	published := 0
	err := r.db.WithinTx(ctx, func(tx ddd.Transaction) error {
		q := r.db.Resolve(tx)

		if r.cfg.Mode == ModeSerialized {
			var locked bool
			if err := q.QueryRow(ctx,
				`SELECT pg_try_advisory_xact_lock(hashtextextended('go-kernel:outbox-relay', 0))`,
			).Scan(&locked); err != nil {
				return fmt.Errorf("acquiring relay lock: %w", err)
			}
			if !locked {
				return nil // another relayer owns this iteration
			}
		}

		query := fetchSerialized
		if r.cfg.Mode == ModeParallel {
			query = fetchParallel
		}
		rows, err := q.Query(ctx, query, r.cfg.BatchSize)
		if err != nil {
			return fmt.Errorf("fetching outbox rows: %w", err)
		}
		batch, err := scanRows(rows)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}

		seqs := make([]int64, 0, len(batch))
		msgs := make([]kafka.RawMessage, 0, len(batch))
		for _, item := range batch {
			seqs = append(seqs, item.seq)
			msgs = append(msgs, item.msg)
		}

		if err := r.producer.SendRaw(ctx, msgs...); err != nil {
			// tx rolls back, rows stay; the first seq tells which row to look
			// at when the same batch keeps failing
			return fmt.Errorf("publishing %d rows starting at seq %d: %w", len(batch), seqs[0], err)
		}
		if _, err := q.Exec(ctx, `DELETE FROM outbox WHERE seq = ANY($1)`, seqs); err != nil {
			return fmt.Errorf("deleting published rows: %w", err)
		}
		published = len(batch)
		return nil
	})
	return published, err
}

func scanRows(rows interface {
	Next() bool
	Scan(dest ...any) error
	Close()
	Err() error
}) ([]row, error) {
	defer rows.Close()
	var batch []row
	for rows.Next() {
		var item row
		var key *string
		if err := rows.Scan(&item.seq, &item.msg.Topic, &key, &item.msg.Payload, &item.headers, &item.createdAt); err != nil {
			return nil, fmt.Errorf("scanning outbox row: %w", err)
		}
		if key != nil {
			item.msg.Key = *key
		}
		if len(item.headers) > 0 {
			if err := json.Unmarshal(item.headers, &item.msg.Headers); err != nil {
				return nil, fmt.Errorf("decoding headers of outbox row %d: %w", item.seq, err)
			}
		}
		// the consumer measures its lag from the enqueue time, so the wait
		// in this table counts; a header set at Enqueue wins
		if item.msg.Headers == nil {
			item.msg.Headers = map[string]string{}
		}
		if item.msg.Headers[kafka.HeaderCreatedAt] == "" {
			item.msg.Headers[kafka.HeaderCreatedAt] = kafka.FormatCreatedAt(item.createdAt)
		}
		batch = append(batch, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading outbox rows: %w", err)
	}
	return batch, nil
}

// PendingStats reports queue depth for monitoring/alerting: row count and
// the age of the oldest pending row (nil when empty). A growing age means
// the relay is down or falling behind.
func (r *Relay) PendingStats(ctx context.Context) (count int, oldestAge *time.Duration, err error) {
	var seconds *float64
	err = r.db.Resolve(ddd.NoTransaction).QueryRow(ctx,
		`SELECT COUNT(*), EXTRACT(EPOCH FROM (NOW() - MIN(created_at)))::float8 FROM outbox`,
	).Scan(&count, &seconds)
	if err != nil {
		return 0, nil, fmt.Errorf("outbox: pending stats: %w", err)
	}
	if seconds != nil {
		age := time.Duration(*seconds * float64(time.Second))
		oldestAge = &age
	}
	return count, oldestAge, nil
}

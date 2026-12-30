// Package outbox sends messages to Kafka that belong to a change in PostgreSQL:
// when the change is committed the message is sent, when it is rolled back it
// isn't, whatever crashes in between.
//
// A program can't commit to the database and to Kafka in one step. So [Enqueue]
// writes the message into a table, in the same transaction as the change, and a
// worker, the [Relay], sends the rows of the table and deletes them:
//
//	in the transaction:  INSERT INTO orders ...; outbox.Enqueue(...)
//	in the relay:        SELECT from outbox, send, DELETE
//
// The table is outbox, and [MigrationSQL] creates it. Applying that is up to you.
//
// A message is sent at least once: when the relay dies after sending and before
// the commit of its delete, it sends the rows again, so receivers have to stand
// a repeat. Messages go in the order in which they were written, for a key at
// least; see [Mode]. A row that can't be sent holds up those behind it.
//
// It takes up to [RelayConfig].Interval until a message leaves, 10 seconds by
// default. For a reaction inside the same process package events is lighter, and
// a message that may get lost can go with kafka.Send.
//
// Enqueue is as safe for several goroutines as the transaction it is given: one
// at a time. The relay may run in every replica of a service. Errors are wrapped
// and have no types of this package.
//
// The module is at v0: a minor version may change this API.
package outbox

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/proto"

	"github.com/KucherenkoIvan/go-kernel/kafka"
	"github.com/KucherenkoIvan/go-kernel/requestid"
)

// MigrationSQL is the outbox table schema — the table is this package's
// contract, applying the migration is the service's duty. Append it to the
// service's migrations verbatim.
//
// seq is the relay's order. The database assigns it, so rows written by one
// transaction, and rows written by different replicas, sort by insertion; an
// id made in the application cannot promise that, since every replica has
// its own clock. The (topic, key, seq) index serves ModeParallel's per-key
// check.
const MigrationSQL = `
CREATE TABLE IF NOT EXISTS outbox (
  seq        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  topic      text NOT NULL,
  key        text,
  payload    bytea NOT NULL,
  headers    jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS outbox_created_at_idx ON outbox (created_at);
CREATE INDEX IF NOT EXISTS outbox_topic_key_seq_idx ON outbox (topic, key, seq);
`

// Exec is the write surface Enqueue needs — postgres.Querier satisfies it,
// so pass client.Resolve(tx).
type Exec interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Option customizes an enqueued message.
type Option func(*kafka.RawMessage)

// WithKey sets the partitioning key — messages with the same key keep their
// order in the table and in Kafka.
func WithKey(key string) Option {
	return func(m *kafka.RawMessage) { m.Key = key }
}

// WithHeader adds a header, delivered as a Kafka header by the relay.
func WithHeader(key, value string) Option {
	return func(m *kafka.RawMessage) {
		if m.Headers == nil {
			m.Headers = map[string]string{}
		}
		m.Headers[key] = value
	}
}

// Enqueue writes one message into the outbox table. Call it inside the same
// transaction that saves the aggregate:
//
//	err := c.txManager.WithinTx(ctx, func(tx ddd.Transaction) error {
//		if err := c.orderRepo.Save(ctx, tx, order); err != nil { return err }
//		return outbox.Enqueue(ctx, c.db.Resolve(tx), OrderPlaced,
//			&eventsv1.OrderPlacedEvent{...}, outbox.WithKey(orderID))
//	})
//
// The context's request id is stored in headers and restored by consumers —
// the id survives the outbox hop.
//
// Messages are relayed in the order they were enqueued. For two transactions
// that order is the order of their inserts, not of their commits, so
// messages about one aggregate keep their order when the aggregate is saved
// before its events are enqueued, as above: the second transaction waits on
// the first one's row.
func Enqueue[T proto.Message](ctx context.Context, q Exec, c kafka.Contract[T], msg T, opts ...Option) error {
	payload, err := kafka.Encode(c, msg)
	if err != nil {
		return fmt.Errorf("outbox: %w", err)
	}

	raw := kafka.RawMessage{Topic: c.Topic, Payload: payload}
	for _, opt := range opts {
		opt(&raw)
	}
	if id := requestid.From(ctx); id != "" {
		if raw.Headers == nil {
			raw.Headers = map[string]string{}
		}
		raw.Headers[requestid.Header] = id
	}

	var headers []byte
	if len(raw.Headers) > 0 {
		if headers, err = json.Marshal(raw.Headers); err != nil {
			return fmt.Errorf("outbox: encoding headers: %w", err)
		}
	}

	var key *string
	if raw.Key != "" {
		key = &raw.Key
	}

	if _, err := q.Exec(ctx,
		`INSERT INTO outbox (topic, key, payload, headers) VALUES ($1, $2, $3, $4)`,
		raw.Topic, key, raw.Payload, headers,
	); err != nil {
		return fmt.Errorf("outbox: enqueueing to %s: %w", raw.Topic, err)
	}
	return nil
}

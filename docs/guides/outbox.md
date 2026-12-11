# Transactional Outbox

## Why

The problem: save data to the DB **and** send an event to Kafka atomically. Send the event first and crash before saving (or the other way around) — and the data diverges.

The solution: the event is written to the `outbox` table **in the same transaction** as the business data. A relay worker periodically reads the table, publishes to Kafka, and deletes the published rows.

```
Service (any replica)
  |
  | (1 transaction)
  ├── INSERT INTO orders ...
  └── outbox.Enqueue()  →  INSERT INTO outbox

Relay (one adapter in the same or a dedicated service)
  | (every 10s)
  ├── SELECT ... ORDER BY seq LIMIT n    (serialized: advisory lock / parallel: SKIP LOCKED)
  ├── producer.SendRaw() per batch
  └── DELETE FROM outbox WHERE seq = ANY(...)
        — all in one transaction: published-and-deleted, or neither
```

Delivery is **at-least-once** (a crash between publish and delete republishes the batch) — consumers are idempotent anyway (see [kafka.md](./kafka.md)). Ordering: the relay publishes in `seq` order, a number the database assigns on insert (see [Ordering](#ordering)).

The kernel side lives in [`outbox`](../../outbox/README.md).

## 1. Producer side: Enqueue

### 1.1 Create the table

The schema is the package's contract, the migration is the service's duty — append `outbox.MigrationSQL` to the service's migrations verbatim. The table has no id of its own: `seq bigint GENERATED ALWAYS AS IDENTITY` is the primary key and the relay's order.

A table created by an earlier version has a `uuid` id and no `seq`. Let the relay drain it, then migrate:

```sql
ALTER TABLE outbox DROP CONSTRAINT outbox_pkey;
ALTER TABLE outbox DROP COLUMN id;
ALTER TABLE outbox ADD COLUMN seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY;
CREATE INDEX IF NOT EXISTS outbox_topic_key_seq_idx ON outbox (topic, key, seq);
```

Rows still pending at that moment get their `seq` in table order, not in creation order, which is why the drain comes first.

### 1.2 Enqueue inside the business transaction

The feature's event-producer port gets an outbox adapter:

```go
// features/order/adapters/pg/event_publisher.go
type OrderEventPublisherOutbox struct {
	db *postgres.Client
}

func (p *OrderEventPublisherOutbox) Publish(ctx context.Context, tx ddd.Transaction, events []domain.OrderEvent) error {
	for _, e := range events {
		switch e := e.(type) {
		case domain.OrderPlacedEvent:
			err := outbox.Enqueue(ctx, p.db.Resolve(tx), kafkacontracts.ExampleOrderPlaced,
				&eventsexamplev1.OrderPlacedEvent{
					OrderId:    string(e.Data.OrderID),
					UserId:     string(e.Data.UserID),
					TotalCents: e.Data.TotalCents,
				},
				outbox.WithKey(string(e.Data.OrderID)))
			if err != nil {
				return err
			}
		}
	}
	return nil
}
```

The use-case stays untouched — `Save(tx) → Publish(tx, PopEvents())` in one `WithinTx`, exactly as the [application layer](../architecture/3-application-layer.md) prescribes. If `Save` fails, nothing is enqueued; if `Enqueue` fails, the save rolls back.

## 2. Relay side

```go
relay := outbox.NewRelay(db, producer, outbox.RelayConfig{
	// Interval: 10s, BatchSize: 100, BatchTimeout: 30s, Mode: serialized — the defaults
})

app.Adapter{Name: "outbox-relay", Run: relay.Run}
```

The relay drains the table on every tick (repeated batches until empty), inside one transaction per batch. A publish failure rolls the batch back — rows stay, the next tick retries.

`BatchTimeout` bounds one batch. When Kafka does not answer in time, the batch rolls back and the relay logs the failure with the id of the batch's first row, then the next tick starts from the same rows. Without the bound a broker outage would leave the relay silent with a transaction open. Keep it above the time a healthy broker needs for a full batch. A batch that always takes longer is never deleted, and the messages Kafka did accept are published again on every tick, so lower `BatchSize` or raise `BatchTimeout` when the log shows repeated timeouts.

Before each iteration the relay pings the broker (any producer with a `Ping` method, which `*kafka.Producer` has). While the ping fails it fetches nothing and logs the failure, so a tick during an outage costs one ping and no database transaction.

The relay never skips a row. A row that Kafka keeps rejecting, for example a message over the broker's size limit, stops everything behind it until someone fixes or removes it, because publishing around it would break the order. Alert on the oldest row's age (see Monitoring) to catch that.

### Modes

Overlap-protection between ticks and between replicas depends on `Mode`:

| | `serialized` (default) | `parallel` |
|---|---|---|
| Mechanism | `pg_try_advisory_xact_lock` — exactly one relayer per iteration | `FOR UPDATE SKIP LOCKED` — concurrent relayers take disjoint rows |
| Ordering | global `ORDER BY seq` | per topic and key; messages with different keys, or with no key, interleave |
| When | consumers depend on order across keys; one relayer's throughput covers the load; simple debugging | high throughput; order matters per key only; multiple replicas scale publishing |

In `parallel` mode a relayer leaves a keyed row alone while an earlier row with the same topic and key is locked by another relayer, and publishes it on a later iteration. A message without a key has no order to keep.

### Ordering

`seq` comes from the database, so it is one sequence for every replica, and rows written by one transaction keep the order of their `Enqueue` calls. An id made in the application cannot do that across replicas: each replica has its own clock.

One limit remains, in both modes. `seq` is assigned when a row is inserted, not when its transaction commits. Of two concurrent transactions the one with the higher `seq` can commit first and be published first. Messages about one aggregate are safe when the use-case saves the aggregate before it enqueues the events, in the same transaction: the second transaction then waits on the first one's row and takes its `seq` after the first has committed. Messages about unrelated aggregates have no such anchor, so do not build a consumer on the global order of concurrent transactions.

### Monitoring

`relay.PendingStats(ctx)` returns the queue depth and the age of the oldest pending row. A growing age means the relay is down or falling behind — the natural alert, and easy to expose as a health check or metric.

The relay adds the row's `created_at` to every message as the `x-created-at` header. The consumer measures its lag from that time, so the number covers the wait in the outbox as well as the trip through Kafka. See [lag](./kafka.md#lag).

## 3. Direct Kafka vs Outbox vs ChannelPublisher

| | Outbox | Direct Kafka | events.ChannelPublisher |
|---|---|---|---|
| Guarantee | at-least-once, atomic with the business tx | at-most-once | at-most-once, in-memory |
| Scope | cross-service | cross-service | same service |
| Latency | seconds (polling) | immediate | immediate (post-commit) |
| Use for | business-critical events | telemetry, side-channels | same-service policies/projectors |

All three sit behind the same producer-port shape — switching is a composition-root change:

```go
var events ports.OrderEventProducer = pg.NewOrderEventPublisherOutbox(db)  // outbox
var events ports.OrderEventProducer = kafkaadapter.NewOrderEventPublisher(producer) // direct
```

## 4. Testing

The relay takes a `RawProducer` interface — tests use a fake and a real Postgres (self-provisioned via testcontainers under `make integration`), no broker needed. `relay.RelayOnce(ctx)` executes one drain manually:

```go
producer := &fakeProducer{}
relay := outbox.NewRelay(db, producer, outbox.RelayConfig{})
n, err := relay.RelayOnce(ctx)
```

See [`outbox/outbox_test.go`](../../outbox/outbox_test.go) for the full pattern, including the rollback-on-publish-failure case.

## Anti-patterns

| Anti-pattern | Why it is bad | The right way |
|-------------|-------------|---------------|
| Save and publish without a shared transaction | Data and events diverge on crashes | `Enqueue` inside the business `WithinTx` |
| Direct Kafka for business-critical events | At-most-once: a crash loses the event | Outbox |
| `parallel` mode with consumers that need order across keys | Batches of different relayers interleave; order holds only per topic and key | `serialized` |
| Enqueueing an aggregate's events before saving the aggregate | Two transactions on one aggregate can take their `seq` in either order | `Save(tx)` first, then `Publish(tx, PopEvents())` |
| Sorting a table that several processes write by a UUIDv7 id to get "creation order" | Ids are ordered within one process only; across processes they follow each clock | A database-assigned column, like the outbox `seq` |
| Deleting rows before the publish succeeds | Lost events | The relay's fetch→publish→delete is one tx — keep it that way |
| Alerting on queue *count* only | A steady small count can still mean "stuck oldest row" | Alert on `PendingStats` oldest age |

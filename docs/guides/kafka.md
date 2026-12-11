# Working with Kafka

Asynchronous communication between services. Contract-first: event schemas are protobuf files in [`contracts/`](../../contracts/README.md), and a contract value pairs the topic with its message type. The runtime side lives in [`kafka`](../../kafka/README.md) (franz-go under the hood — pure Go, no librdkafka/cgo).

## 1. Describe the event contract

Create the schema in `contracts/proto/events/<domain>/v1/`:

```protobuf
// contracts/proto/events/example/v1/order.proto
syntax = "proto3";

package events.example.v1;

message OrderPlacedEvent {
  string order_id = 1;
  string user_id = 2;
  int64 total_cents = 3;
}
```

Generate (`cd contracts && buf generate`), then declare the contract — the pairing of topic and type that producers and consumers share:

```go
// contracts/kafkacontracts/example.go
var ExampleOrderPlaced = kafka.NewContract[*eventsexamplev1.OrderPlacedEvent]("example.order-placed.v1")
```

Topic naming: `<domain>.<event>.<version>`. Events are facts, named in past tense.

## 2. Consume

The Kafka handler is an adapter (`features/<feature>/adapters/kafka/`): decode is already done by the contract, so it maps the message and calls a policy or command.

```go
// cmd/<app>/main.go
consumer := kafka.NewConsumer(kafka.ConsumerConfig{
	Brokers: cfg.KafkaBrokers,
	GroupID: "myservice", // offsets are tracked per group
	Logger:  logger,
})
kafka.Subscribe(consumer, kafkacontracts.ExampleOrderPlaced, orderHandler.Handle)

app.Adapter{Name: "kafka-consumer", Run: consumer.Run}
```

```go
// features/order/adapters/kafka/order_placed_handler.go
func (h *OrderPlacedHandler) Handle(ctx context.Context, msg *eventsexamplev1.OrderPlacedEvent, meta kafka.Meta) error {
	return h.createOrder.Execute(ctx, domain.OrderID(msg.GetOrderId()), domain.UserID(msg.GetUserId()))
}
```

### Offset semantics (at-least-once)

The offset is committed **only after the handler returns nil**. Returning an error means "redeliver": the consumer retries the same message with exponential backoff (1s → 30s cap) and does not advance past it, so handlers MUST be idempotent. By default the retries never end, and a message that keeps failing blocks its partition. The [dead-letter topic](#dead-letter-topic) bounds them.

On shutdown the consumer stops at the message in hand. It commits the offsets of the messages it already handled and leaves the rest of the fetched batch for the next start, so a deploy does not redo finished work. One consumer handles all its topics in one loop, so a message that keeps failing holds back every topic of that consumer until it succeeds or is dead-lettered.

- Do not swallow errors if you want the retry. Return them.
- A payload that cannot be *decoded* is logged and skipped, since retrying cannot fix a bad payload. With a dead-letter topic it is moved there instead of being dropped.

### Dead-letter topic

Opt in per consumer:

```go
consumer := kafka.NewConsumer(kafka.ConsumerConfig{
	Brokers: cfg.KafkaBrokers,
	GroupID: "myservice",
	DeadLetter: &kafka.DeadLetter{
		Producer:    producer, // *kafka.Producer
		MaxAttempts: 3,        // handler runs per message, default 3
		MaxInARow:   5,        // stop the consumer after that many failed messages in a row, default 5
	},
})
```

| What happens | Result |
|---|---|
| The handler failed `MaxAttempts` times on one message | The message is published to `<topic>.dlq` (`TopicSuffix`), then its offset is committed |
| The payload cannot be decoded | Moved at once, without attempts |
| The dead-letter topic does not accept the message | The consumer retries the publish and commits nothing. A message is never dropped |
| `MaxInARow` messages of one topic in a row used up their attempts | `Run` returns an error and the service shuts down. The last of those messages stays in its topic, uncommitted |

The dead-lettered message keeps its payload, key and headers, so the source contract decodes it: `kafka.NewContract[*eventsexamplev1.OrderPlacedEvent](contract.Topic + ".dlq")`. The consumer adds these headers:

| Header | Value |
|---|---|
| `x-dead-letter-topic`, `x-dead-letter-partition`, `x-dead-letter-offset` | Where the message came from |
| `x-dead-letter-group` | The consumer group that gave up |
| `x-dead-letter-reason` | `handler_failed` or `undecodable` |
| `x-dead-letter-error` | The last error, cut to 1024 bytes |
| `x-dead-letter-attempts` | How many times the handler ran |
| `x-dead-letter-at` | When the message was moved, RFC 3339 UTC |

Two things to know before turning it on:

- **Order.** A dead-lettered message is taken out of its key's order, and the messages after it are handled without it. Keep the default for handlers that need every message of a key.
- **Outages.** A database that is down fails every message. `MaxInARow` is the guard: the consumer stops after a few failed messages in a row instead of moving the whole topic. The count is kept per topic, a handler success resets it, and undecodable payloads do not count. With the default of 5, an outage moves at most 4 messages of a topic before the consumer stops. The count starts again when the service starts, so each restart during an outage can move 4 more: the restarts need a backoff, which an orchestrator's crash loop has.

### Lag

Every message carries the `x-created-at` header (`kafka.HeaderCreatedAt`): `kafka.Send` stamps the send time, and the outbox relay stamps the time the row was enqueued, so the wait in the outbox counts. The consumer reads it into `Meta.CreatedAt` and falls back to the record timestamp when the header is missing.

`ConsumerConfig.OnHandled` receives the time from creation to the end of a successful handler, for every message. It is the place to feed a metric or to log slow deliveries:

```go
OnHandled: func(ctx context.Context, meta kafka.Meta, lag time.Duration) {
	if lag > time.Minute {
		logger.WarnContext(ctx, "event applied late", "topic", meta.Topic, "lag", lag)
	}
},
```

The consumer also logs the lag of each handled message at debug level. A new consumer group reading a topic from the start sees the age of the old events as lag.

### Starting offset for a new consumer group

The default is `earliest` — it applies only when the group has no committed offset (first start, expired retention, renamed group, new partitions). Safe default: accumulated events are not lost; idempotent handlers reprocess them. For topics where history is noise (metrics, ephemeral fan-out), set `FromLatest: true` explicitly.

## 3. Produce

### Via outbox (recommended)

Business-critical events must be atomic with the state change — use the [transactional outbox](./outbox.md).

### Direct

For telemetry and side-channel notifications, where losing a message on a crash is acceptable:

```go
producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: cfg.KafkaBrokers})

err = kafka.Send(ctx, producer, kafkacontracts.ExampleOrderPlaced,
	&eventsexamplev1.OrderPlacedEvent{OrderId: string(order.ID())},
	kafka.WithKey(string(order.ID()))) // same key → same partition → ordered
```

## Health check & lifecycle

Both sides register on the service's checker (see [service runtime](./service-runtime.md)); the producer also closes through the app runner so buffered messages flush on shutdown:

```go
health.Check{Name: "kafka-producer", Check: producer.Ping}
health.Check{Name: "kafka-consumer", Check: consumer.Ping}
app.Adapter{Name: "kafka-producer", Close: producer.Close}
```

The consumer check matters more than it looks: the poll loop deliberately **survives** broker outages (fetch errors are logged, not fatal — transient blips must not crash the service), so a consumer that lost its broker keeps "running" while consuming nothing. `consumer.Ping` is what turns that state red — and it also fails before `Run` has started, catching a consumer that never came up.

## Request-id propagation

`kafka.Send` (and `outbox.Enqueue`) writes the context's request id into message headers; the consumer restores it into the handler's context. One id traces a request through HTTP → use-case → outbox → Kafka → the next service's handler.

## Testing

Integration tests run against a real broker, self-provisioned via testcontainers: `make integration` (or `INTEGRATION=1 go test ./kafka/`); set `TEST_KAFKA_BROKERS` to use your own instead. Code that *publishes* is usually tested with a fake `Producer`-port implementation; the broker round-trip is the kernel's job to verify, not every feature's.

## Anti-patterns

| Anti-pattern | The right way |
|-------------|---------------|
| Business-critical events via direct `Send` | Outbox — atomic with the business transaction |
| Handler swallows the error and returns nil | Return the error — that is the retry mechanism |
| A dead-letter topic on a handler that needs every message of a key | Keep the default (retry until success), or make the handler tolerate a gap |
| `MaxInARow: -1` to stop the restarts during an outage | The stop is what keeps an outage from emptying the topic into the dead-letter topic |
| A dead-letter topic nobody reads | Alert on it and replay it: subscribe to `<topic>.dlq` with the same contract |
| Non-idempotent handlers | At-least-once delivery makes duplicates a fact of life |
| Publishing domain objects | Map to the protobuf contract in the adapter |
| Topic strings inline at call sites | One contract value in `contracts/kafkacontracts/` |

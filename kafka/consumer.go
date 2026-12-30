package kafka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strconv"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"

	"github.com/KucherenkoIvan/go-kernel/requestid"
)

// Meta is the message envelope available to handlers.
type Meta struct {
	Topic     string
	Partition int32
	Offset    int64
	Key       string
	Headers   map[string]string
	Timestamp time.Time
	// CreatedAt is when the producer created the event, from the
	// HeaderCreatedAt header: kafka.Send stamps the send time, the outbox
	// relay stamps the time the row was enqueued, so the wait in the outbox
	// counts. Without a readable header it equals Timestamp.
	CreatedAt time.Time
}

// ConsumerConfig configures a consumer group.
type ConsumerConfig struct {
	Brokers []string
	// GroupID identifies the consumer group; offsets are tracked per group.
	GroupID string
	// FromLatest starts a NEW group at the end of the topic instead of the
	// beginning. The default (earliest) is the safe one: accumulated events
	// are not lost, idempotent handlers reprocess them. Set it only for
	// topics where history is noise (metrics, ephemeral fan-out).
	FromLatest bool
	// DeadLetter, when set, bounds the retries: a message whose handler
	// keeps failing is moved to a dead-letter topic and the consumer goes
	// on. Nil keeps the default, retry until the handler succeeds.
	DeadLetter *DeadLetter
	// OnHandled, when set, is called after every message a handler finished
	// without an error, with the time from the event's creation
	// (Meta.CreatedAt) to that moment. It is the hook for lag metrics and
	// alerts; it runs on the consume loop, so keep it fast.
	OnHandled func(ctx context.Context, meta Meta, lag time.Duration)
	// Logger for handler errors. Defaults to slog.Default().
	Logger *slog.Logger
}

// RawSender publishes serialized messages. *Producer satisfies it.
type RawSender interface {
	SendRaw(ctx context.Context, msgs ...RawMessage) error
}

// DeadLetter configures the dead-letter topic of a consumer.
//
// A message whose handler failed MaxAttempts times is published, payload and
// key unchanged, to the source topic's name plus TopicSuffix, and its offset
// is committed. The original headers are kept and the HeaderDeadLetter*
// headers say where the message came from and why it was moved. A payload
// that cannot be decoded is moved at once, without attempts.
//
// The move itself is never skipped: while the dead-letter topic does not
// accept the message, the consumer retries the publish and commits nothing.
//
// A dead-lettered message is taken out of its key's order: the messages
// after it are handled without it. Turn the dead-letter topic on only for
// handlers that can live with that.
type DeadLetter struct {
	// Producer publishes the dead-lettered messages. Required.
	Producer RawSender
	// MaxAttempts is how many times the handler may fail on one message
	// before the message is moved. Default 3.
	MaxAttempts int
	// TopicSuffix is appended to the source topic's name. Default ".dlq".
	TopicSuffix string
	// MaxInARow stops the consumer when that many messages of one topic in
	// a row have used up their attempts: Run returns an error and the last
	// of those messages stays in its topic, uncommitted. A row of failures
	// means a broken dependency, not bad messages, and without the stop an
	// outage would move the whole topic to the dead-letter topic. The count
	// is kept per topic, so a healthy topic does not hide a broken one, and
	// messages that cannot be decoded do not count. Default 5; a negative
	// value never stops the consumer.
	//
	// The count starts again with every Run. A service that is restarted
	// during an outage moves up to MaxInARow-1 messages per start, so the
	// restarts need a backoff, as an orchestrator's crash loop has.
	MaxInARow int
}

// Headers the consumer adds to a dead-lettered message.
const (
	HeaderDeadLetterTopic     = "x-dead-letter-topic"     // source topic
	HeaderDeadLetterPartition = "x-dead-letter-partition" // source partition
	HeaderDeadLetterOffset    = "x-dead-letter-offset"    // source offset
	HeaderDeadLetterGroup     = "x-dead-letter-group"     // consumer group that gave up
	HeaderDeadLetterReason    = "x-dead-letter-reason"    // DeadLetterHandlerFailed or DeadLetterUndecodable
	HeaderDeadLetterError     = "x-dead-letter-error"     // the last error, cut to 1024 bytes
	HeaderDeadLetterAttempts  = "x-dead-letter-attempts"  // how many times the handler ran
	HeaderDeadLetterAt        = "x-dead-letter-at"        // when it was moved, RFC 3339 UTC
)

// Values of HeaderDeadLetterReason.
const (
	DeadLetterHandlerFailed = "handler_failed"
	DeadLetterUndecodable   = "undecodable"
)

const (
	defaultMaxAttempts = 3
	defaultTopicSuffix = ".dlq"
	defaultMaxInARow   = 5
	maxErrorHeader     = 1024
)

// undecodableError marks a payload the contract cannot decode: no retry
// fixes it.
type undecodableError struct{ err error }

func (e *undecodableError) Error() string { return e.err.Error() }
func (e *undecodableError) Unwrap() error { return e.err }

// Consumer is a consumer group dispatching messages to per-contract
// handlers. Wire it as an app.Adapter:
//
//	c := kafka.NewConsumer(kafka.ConsumerConfig{Brokers: ..., GroupID: "myservice"})
//	kafka.Subscribe(c, OrderPlaced, handler.Handle)
//	app.Adapter{Name: "kafka-consumer", Run: c.Run}
type Consumer struct {
	cfg      ConsumerConfig
	handlers map[string]func(ctx context.Context, m Meta, payload []byte) error

	mu     sync.RWMutex
	client *kgo.Client // set by Run; nil before start and after stop
}

// NewConsumer makes a consumer. It connects when Run starts.
func NewConsumer(cfg ConsumerConfig) *Consumer {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.DeadLetter != nil {
		dl := *cfg.DeadLetter // the caller's struct stays as it was
		if dl.MaxAttempts <= 0 {
			dl.MaxAttempts = defaultMaxAttempts
		}
		if dl.TopicSuffix == "" {
			dl.TopicSuffix = defaultTopicSuffix
		}
		if dl.MaxInARow == 0 {
			dl.MaxInARow = defaultMaxInARow
		}
		cfg.DeadLetter = &dl
	}
	return &Consumer{
		cfg:      cfg,
		handlers: map[string]func(ctx context.Context, m Meta, payload []byte) error{},
	}
}

// Subscribe registers the handler for a contract's topic. Call it
// before Run. One handler per topic.
//
// Offset semantics (at-least-once): the offset is committed only after the
// handler returns nil. An error means "redeliver" — the consumer retries the
// same message with backoff and does not advance past it, so handlers must
// be idempotent. A payload that cannot be decoded is logged and skipped —
// retrying cannot fix it. ConsumerConfig.DeadLetter bounds the retries and
// keeps the undecodable payloads: see DeadLetter.
//
// On shutdown the consumer stops at the message in hand: the offsets of the
// messages already handled are committed, the rest of the fetched batch is
// left for the next start.
func Subscribe[T proto.Message](c *Consumer, contract Contract[T], handle func(ctx context.Context, msg T, meta Meta) error) {
	if _, dup := c.handlers[contract.Topic]; dup {
		panic(fmt.Sprintf("kafka: duplicate subscription for topic %s", contract.Topic))
	}
	c.handlers[contract.Topic] = func(ctx context.Context, meta Meta, payload []byte) error {
		msg, err := Decode(contract, payload)
		if err != nil {
			return &undecodableError{err: err}
		}
		return handle(ctx, msg, meta)
	}
}

// Ping verifies the consumer's own broker connectivity — for health checks.
// It fails until Run has started (and after it has stopped), so a registered
// check also catches a consumer that never came up.
//
// This check exists because the poll loop deliberately survives broker
// outages (fetch errors are logged, not fatal) — without it, a consumer that
// lost its broker would sit consuming nothing while /healthz stays green.
func (c *Consumer) Ping(ctx context.Context) error {
	c.mu.RLock()
	client := c.client
	c.mu.RUnlock()
	if client == nil {
		return fmt.Errorf("kafka: consumer %q is not running", c.cfg.GroupID)
	}
	return client.Ping(ctx)
}

// commitTimeout bounds one offset commit, including the last one on shutdown.
const commitTimeout = 5 * time.Second

// deadLetterTimeout bounds one publish to the dead-letter topic.
const deadLetterTimeout = 10 * time.Second

// retryBase is the delay before the first retry; a variable for tests.
var retryBase = time.Second

// retryBackoff returns the delay before the attempt-th retry (1-based),
// capped at 30s.
func retryBackoff(attempt int) time.Duration {
	backoff := retryBase << min(attempt-1, 5) // 1s, 2s, 4s, 8s, 16s, 32s→30s cap
	return min(backoff, 30*time.Second)
}

// Run consumes until ctx is cancelled. Blocks; returns nil on graceful stop.
func (c *Consumer) Run(ctx context.Context) error {
	if len(c.handlers) == 0 {
		return fmt.Errorf("kafka: consumer %q has no subscriptions", c.cfg.GroupID)
	}
	if dl := c.cfg.DeadLetter; dl != nil && dl.Producer == nil {
		return fmt.Errorf("kafka: consumer %q has a dead-letter topic without a producer", c.cfg.GroupID)
	}

	topics := make([]string, 0, len(c.handlers))
	for topic := range c.handlers {
		topics = append(topics, topic)
	}

	resetOffset := kgo.NewOffset().AtStart()
	if c.cfg.FromLatest {
		resetOffset = kgo.NewOffset().AtEnd()
	}

	client, err := kgo.NewClient(
		kgo.SeedBrokers(c.cfg.Brokers...),
		kgo.ConsumerGroup(c.cfg.GroupID),
		kgo.ConsumeTopics(topics...),
		kgo.ConsumeResetOffset(resetOffset),
		kgo.DisableAutoCommit(),
	)
	if err != nil {
		return fmt.Errorf("kafka: creating consumer: %w", err)
	}
	c.mu.Lock()
	c.client = client
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.client = nil
		c.mu.Unlock()
		client.Close()
	}()

	failedInARow := map[string]int{} // per topic
	for {
		fetches := client.PollFetches(ctx)
		if ctx.Err() != nil {
			return nil
		}
		for _, fetchErr := range fetches.Errors() {
			c.cfg.Logger.Error("kafka: fetch error",
				"topic", fetchErr.Topic, "partition", fetchErr.Partition, "error", fetchErr.Err)
		}

		var done []*kgo.Record
		var stop error
		fetches.EachRecord(func(record *kgo.Record) {
			if ctx.Err() != nil || stop != nil {
				return // stopping: the rest of the fetch stays uncommitted and redelivers
			}
			switch c.process(ctx, record, failedInARow[record.Topic]) {
			case handled:
				done = append(done, record)
				failedInARow[record.Topic] = 0
			case undecodable:
				done = append(done, record)
			case deadLettered:
				done = append(done, record)
				failedInARow[record.Topic]++
			case exhausted:
				stop = fmt.Errorf("kafka: consumer %q stopped: %d messages in a row failed every attempt, the last at %s[%d]@%d",
					c.cfg.GroupID, failedInARow[record.Topic]+1, record.Topic, record.Partition, record.Offset)
			case interrupted:
			}
		})

		if len(done) > 0 {
			// not ctx: on shutdown it is already cancelled, and the work
			// finished before the cancel would be redelivered after a restart
			commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
			err := client.CommitRecords(commitCtx, done...)
			cancel()
			if err != nil {
				c.cfg.Logger.Error("kafka: committing offsets", "error", err)
			}
		}
		if stop != nil {
			return stop
		}
	}
}

// outcome is what became of one record.
type outcome int

const (
	handled      outcome = iota // the handler succeeded: commit
	undecodable                 // skipped or dead-lettered as undecodable: commit
	deadLettered                // attempts used up, moved to the dead-letter topic: commit
	exhausted                   // attempts used up and the row is full: stop the consumer
	interrupted                 // shutting down: the offset stays uncommitted, the message redelivers
)

// process runs the handler for one record until it succeeds, the attempts
// run out or ctx is cancelled. failedInARow counts the records of this topic
// before this one that ended in the dead-letter topic with no success in
// between.
func (c *Consumer) process(ctx context.Context, record *kgo.Record, failedInARow int) outcome {
	meta := recordMeta(record)
	handle := c.handlers[record.Topic]
	if handle == nil {
		return handled // topic without handler (should not happen) — skip
	}

	msgCtx := ctx
	if id := meta.Headers[requestid.Header]; id != "" {
		msgCtx = requestid.WithIncoming(ctx, id)
	}
	dl := c.cfg.DeadLetter

	for attempt := 1; ; attempt++ {
		err := handle(msgCtx, meta, record.Value)
		if err == nil {
			c.observeHandled(msgCtx, meta)
			return handled
		}

		if ctx.Err() != nil {
			return interrupted // a failure during shutdown says nothing about the message
		}

		var bad *undecodableError
		if errors.As(err, &bad) {
			if dl == nil {
				c.cfg.Logger.Error("kafka: undecodable message skipped",
					"topic", meta.Topic, "partition", meta.Partition, "offset", meta.Offset, "error", err)
				return undecodable // poison pill: retry cannot fix a bad payload
			}
			if !c.deadLetter(ctx, record, meta, DeadLetterUndecodable, 0, err) {
				return interrupted
			}
			return undecodable
		}

		if dl != nil && attempt >= dl.MaxAttempts {
			if dl.MaxInARow > 0 && failedInARow+1 >= dl.MaxInARow {
				c.cfg.Logger.Error("kafka: handler failed, attempts used up, stopping the consumer",
					"topic", meta.Topic, "partition", meta.Partition, "offset", meta.Offset,
					"attempt", attempt, "error", err)
				return exhausted
			}
			if !c.deadLetter(ctx, record, meta, DeadLetterHandlerFailed, attempt, err) {
				return interrupted
			}
			return deadLettered
		}

		c.cfg.Logger.Error("kafka: handler failed, will retry",
			"topic", meta.Topic, "partition", meta.Partition, "offset", meta.Offset,
			"attempt", attempt, "error", err)

		select {
		case <-ctx.Done():
			return interrupted
		case <-time.After(retryBackoff(attempt)):
		}
	}
}

// observeHandled reports the lag of a handled message.
func (c *Consumer) observeHandled(ctx context.Context, meta Meta) {
	lag := time.Since(meta.CreatedAt)
	c.cfg.Logger.Debug("kafka: message handled",
		"topic", meta.Topic, "partition", meta.Partition, "offset", meta.Offset, "lag", lag)
	if c.cfg.OnHandled != nil {
		c.cfg.OnHandled(ctx, meta, lag)
	}
}

// deadLetter publishes the record to its dead-letter topic, retrying until
// the topic accepts it. Reports false when ctx was cancelled first.
func (c *Consumer) deadLetter(ctx context.Context, record *kgo.Record, meta Meta, reason string, attempts int, cause error) bool {
	dl := c.cfg.DeadLetter
	text := cause.Error()
	if len(text) > maxErrorHeader {
		text = text[:maxErrorHeader]
	}
	headers := make(map[string]string, len(meta.Headers)+8)
	maps.Copy(headers, meta.Headers)
	headers[HeaderDeadLetterTopic] = meta.Topic
	headers[HeaderDeadLetterPartition] = strconv.FormatInt(int64(meta.Partition), 10)
	headers[HeaderDeadLetterOffset] = strconv.FormatInt(meta.Offset, 10)
	headers[HeaderDeadLetterGroup] = c.cfg.GroupID
	headers[HeaderDeadLetterReason] = reason
	headers[HeaderDeadLetterError] = text
	headers[HeaderDeadLetterAttempts] = strconv.Itoa(attempts)
	headers[HeaderDeadLetterAt] = time.Now().UTC().Format(time.RFC3339Nano)

	msg := RawMessage{
		Topic:   meta.Topic + dl.TopicSuffix,
		Key:     meta.Key,
		Payload: record.Value,
		Headers: headers,
	}
	for try := 1; ; try++ {
		sendCtx, cancel := context.WithTimeout(ctx, deadLetterTimeout)
		err := dl.Producer.SendRaw(sendCtx, msg)
		cancel()
		if err == nil {
			c.cfg.Logger.Error("kafka: message moved to the dead-letter topic",
				"topic", meta.Topic, "partition", meta.Partition, "offset", meta.Offset,
				"deadLetterTopic", msg.Topic, "reason", reason, "attempts", attempts, "error", cause)
			return true
		}
		c.cfg.Logger.Error("kafka: publishing to the dead-letter topic failed, will retry",
			"topic", meta.Topic, "partition", meta.Partition, "offset", meta.Offset,
			"deadLetterTopic", msg.Topic, "try", try, "error", err)

		select {
		case <-ctx.Done():
			return false
		case <-time.After(retryBackoff(try)):
		}
	}
}

func recordMeta(record *kgo.Record) Meta {
	headers := make(map[string]string, len(record.Headers))
	for _, h := range record.Headers {
		headers[h.Key] = string(h.Value)
	}
	createdAt := record.Timestamp
	if raw := headers[HeaderCreatedAt]; raw != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			createdAt = t
		}
	}
	return Meta{
		Topic:     record.Topic,
		Partition: record.Partition,
		Offset:    record.Offset,
		Key:       string(record.Key),
		Headers:   headers,
		Timestamp: record.Timestamp,
		CreatedAt: createdAt,
	}
}

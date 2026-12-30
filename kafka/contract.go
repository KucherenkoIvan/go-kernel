// Package kafka sends and receives protocol buffer messages over Kafka, with a
// type for each topic. It is built on the client franz-go.
//
// A [Contract] pairs a topic with the type of its messages. The sender and the
// receiver use the same one, so neither can mistake the type:
//
//	var OrderPlaced = kafka.NewContract[*eventsv1.OrderPlacedEvent]("example.order-placed.v1")
//
// [Send] sends a message through a [Producer]. [Subscribe] gives a [Consumer] the
// function that handles a topic's messages, and [Consumer.Run] receives them.
//
// A consumer gets a message at least once: the handler may see it again after a
// crash, so handling it twice must do no harm. When a handler returns an error,
// the consumer tries the same message again, after 1 second at first and at most
// 30, and everything behind it waits. [DeadLetter] puts an end to that. A payload
// that can't be decoded is logged and skipped, or with DeadLetter moved. A
// message of another type may decode, with wrong or empty fields: the format
// doesn't name its type.
//
// Send isn't tied to a database transaction: when the process dies between the
// commit and the send, the message is never sent. If that matters, use package
// outbox. Connections are plaintext and without a login, for brokers in a
// private network; there is no option for TLS or SASL.
//
// A Producer may be used from several goroutines. A Consumer is set up first,
// then Run is called once at a time, and handlers run one after another on Run's
// goroutine; for more at once, start more processes with the same group. The
// zero values of both don't work: use [NewProducer] and [NewConsumer]. Errors are
// wrapped and have no types of this package.
//
// The module is at v0: a minor version may change this API.
package kafka

import (
	"fmt"

	"google.golang.org/protobuf/proto"
)

// Contract binds a topic to its protobuf message type. A payload
// is the message in the binary protocol buffer format, with nothing before it.
type Contract[T proto.Message] struct {
	Topic string
}

// NewContract declares a contract. Topic naming convention:
// "<domain>.<event>.<version>", e.g. "example.order-placed.v1".
func NewContract[T proto.Message](topic string) Contract[T] {
	return Contract[T]{Topic: topic}
}

// Encode serializes a message for the contract's topic.
func Encode[T proto.Message](c Contract[T], msg T) ([]byte, error) {
	payload, err := proto.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("kafka: encoding %s: %w", c.Topic, err)
	}
	return payload, nil
}

// Decode deserializes a payload from the contract's topic.
func Decode[T proto.Message](c Contract[T], payload []byte) (T, error) {
	var zero T
	msg := zero.ProtoReflect().Type().New().Interface().(T) //nolint:errcheck // constructed from T itself
	if err := proto.Unmarshal(payload, msg); err != nil {
		return zero, fmt.Errorf("kafka: decoding %s: %w", c.Topic, err)
	}
	return msg, nil
}

package kafka_test

import (
	"context"
	"fmt"
	"log"
	"os/signal"
	"syscall"

	eventsv1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/events/example/v1"
	"github.com/KucherenkoIvan/go-kernel/kafka"
)

// OrderPlaced is declared once, where the sender and the receiver import it.
var OrderPlaced = kafka.NewContract[*eventsv1.OrderPlacedEvent]("example.order-placed.v1")

// The sender. It needs a broker, so it isn't run as a test.
func ExampleSend() {
	ctx := context.Background()
	producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: []string{"localhost:9092"}})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = producer.Close(ctx) }()

	event := &eventsv1.OrderPlacedEvent{OrderId: "o-1", TotalCents: 450}
	if err := kafka.Send(ctx, producer, OrderPlaced, event, kafka.WithKey(event.GetOrderId())); err != nil {
		log.Print(err)
	}
}

// The receiver. It needs a broker, so it isn't run as a test.
func ExampleSubscribe() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()

	consumer := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: []string{"localhost:9092"},
		GroupID: "receipts",
	})
	kafka.Subscribe(consumer, OrderPlaced, func(_ context.Context, event *eventsv1.OrderPlacedEvent, meta kafka.Meta) error {
		fmt.Println(event.GetOrderId(), "placed at", meta.CreatedAt)
		return nil // an error has the message handled again
	})
	if err := consumer.Run(ctx); err != nil {
		log.Print(err)
	}
}

func ExampleContract() {
	payload, err := kafka.Encode(OrderPlaced, &eventsv1.OrderPlacedEvent{OrderId: "o-1", TotalCents: 450})
	if err != nil {
		log.Fatal(err)
	}
	event, err := kafka.Decode(OrderPlaced, payload)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(OrderPlaced.Topic, event.GetOrderId(), event.GetTotalCents())
	// Output: example.order-placed.v1 o-1 450
}

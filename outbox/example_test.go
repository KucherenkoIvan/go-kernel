package outbox_test

import (
	"context"
	"log"
	"os/signal"
	"syscall"

	eventsv1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/events/example/v1"
	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/kafka"
	"github.com/KucherenkoIvan/go-kernel/outbox"
	"github.com/KucherenkoIvan/go-kernel/postgres"
)

// It needs PostgreSQL and Kafka, so it isn't run as a test.
func Example() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	db := postgres.MustConnect(ctx, "postgres://shop:secret@localhost:5432/shop")
	defer db.Close()
	if _, err := db.Pool().Exec(ctx, outbox.MigrationSQL); err != nil {
		log.Fatal(err)
	}
	orderPlaced := kafka.NewContract[*eventsv1.OrderPlacedEvent]("example.order-placed.v1")

	// The order and its message are written together, or neither is.
	err := db.WithinTx(ctx, func(tx ddd.Transaction) error {
		q := db.Resolve(tx)
		if _, err := q.Exec(ctx, "INSERT INTO orders (id) VALUES ($1)", "o-1"); err != nil {
			return err
		}
		return outbox.Enqueue(ctx, q, orderPlaced, &eventsv1.OrderPlacedEvent{OrderId: "o-1"}, outbox.WithKey("o-1"))
	})
	if err != nil {
		log.Fatal(err)
	}

	// The relay sends what is in the table, until ctx ends.
	producer, err := kafka.NewProducer(kafka.ProducerConfig{Brokers: []string{"localhost:9092"}})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = producer.Close(context.WithoutCancel(ctx)) }()
	if err := outbox.NewRelay(db, producer, outbox.RelayConfig{}).Run(ctx); err != nil {
		log.Fatal(err)
	}
}

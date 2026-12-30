package events_test

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/ddd/dddtest"
	"github.com/KucherenkoIvan/go-kernel/events"
)

func Example() {
	type orderPaid struct{ OrderID string }
	ctx, cancel := context.WithCancel(context.Background())

	publisher := events.NewChannelPublisher()
	publisher.Subscribe(events.Handler{
		Name:   "send-receipt",
		Events: []string{"OrderPaid"},
		Handle: func(_ context.Context, event ddd.DomainEvent) error {
			fmt.Println("receipt for", event.(ddd.Event[orderPaid]).Data.OrderID)
			return nil
		},
	})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = publisher.Run(ctx)
	}()

	txs := &dddtest.FakeTxManager{} // postgres.Client or sqlite.Client in a service
	pay := func(id string, fail error) error {
		return txs.WithinTx(ctx, func(tx ddd.Transaction) error {
			if err := publisher.Publish(ctx, tx, ddd.NewEvent("OrderPaid", orderPaid{OrderID: id})); err != nil {
				return err
			}
			return fail // an error rolls back, and the event is never delivered
		})
	}
	if err := pay("o-1", nil); err != nil {
		log.Fatal(err)
	}
	fmt.Println("o-2:", pay("o-2", errors.New("card refused")))

	cancel()
	<-stopped
	if err := publisher.Close(context.Background()); err != nil {
		log.Fatal(err)
	}
	// Unordered output:
	// receipt for o-1
	// o-2: card refused
}

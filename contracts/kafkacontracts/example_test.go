package kafkacontracts_test

import (
	"fmt"
	"log"

	eventsexamplev1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/events/example/v1"
	"github.com/KucherenkoIvan/go-kernel/contracts/kafkacontracts"
	"github.com/KucherenkoIvan/go-kernel/kafka"
)

// Both ends name the variable, and neither the topic nor the type.
func Example() {
	payload, err := kafka.Encode(kafkacontracts.ExampleOrderPlaced, &eventsexamplev1.OrderPlacedEvent{OrderId: "o-1"})
	if err != nil {
		log.Fatal(err)
	}
	event, err := kafka.Decode(kafkacontracts.ExampleOrderPlaced, payload)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(kafkacontracts.ExampleOrderPlaced.Topic, event.GetOrderId())
	// Output: example.order-placed.v1 o-1
}

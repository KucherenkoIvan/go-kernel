// Package kafkacontracts shows how to declare Kafka topics for several services
// in one place: a variable for each event, which pairs the topic's name with the
// protocol buffer type of its messages.
//
// A service that sends the event and one that receives it import the same
// variable, so they can't disagree on the name or the type. [ExampleOrderPlaced]
// is an example, with a made-up event. Copy the pattern into a package of your
// own; there is nothing here for a real service to import.
//
// The variables are only read, so any goroutine may use them. The module is at
// v0: a minor version may change this package.
package kafkacontracts

import (
	eventsexamplev1 "github.com/KucherenkoIvan/go-kernel/contracts/gen/events/example/v1"
	"github.com/KucherenkoIvan/go-kernel/kafka"
)

// example domain

var ExampleOrderPlaced = kafka.NewContract[*eventsexamplev1.OrderPlacedEvent]("example.order-placed.v1")

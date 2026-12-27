// Package stock breaks each of the rules.
package stock

import (
	"github.com/KucherenkoIvan/go-kernel/events"

	"example.com/broken/internal/features/stock/adapters/files"
	"example.com/broken/internal/features/stock/adapters/rest"
	"example.com/broken/internal/features/stock/application/usecases/count"
	"example.com/broken/internal/features/stock/domain"
)

type Feature struct{ handlers *rest.Handlers }

func New() *Feature {
	stocks, pub := &files.Stocks{}, events.NewChannelPublisher()
	take := count.NewTakeCommand(stocks, pub)
	pub.Subscribe(events.Handler{Name: "idle", Events: []string{domain.TakenEventName}, Handle: count.NewIdlePolicy().Handle})
	pub.Subscribe(events.Handler{Name: "left", Events: []string{domain.TakenEventName}, Handle: count.NewLeftProjector(take).Handle})
	return &Feature{rest.New(take, count.NewLeftQuery(stocks), count.NewRecounter(stocks), stocks)}
}

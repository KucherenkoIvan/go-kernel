// Package orders does everything as the docs have it.
package orders

import (
	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/events"

	"example.com/kept/internal/features/orders/adapters/jobs"
	"example.com/kept/internal/features/orders/adapters/rest"
	"example.com/kept/internal/features/orders/adapters/storage"
	"example.com/kept/internal/features/orders/application/usecases/payorder"
	"example.com/kept/internal/features/orders/application/usecases/shiporder"
	"example.com/kept/internal/features/orders/application/usecases/vieworders"
	"example.com/kept/internal/features/orders/domain"
	"example.com/kept/internal/shared/infra/web"
)

type Feature struct {
	handlers *rest.Handlers
	Late     *jobs.Late
}

func New() *Feature {
	orders, list, pub := storage.NewOrders("orders"), &storage.List{}, events.NewChannelPublisher()
	ship := shiporder.NewShipCommand(orders)
	policy, projector := shiporder.NewShipPolicy(ship), vieworders.NewListProjector(list)
	pub.Subscribe(events.Handler{Name: "ship", Events: []string{domain.OrderPaidEventName, domain.OrderShippedEventName}, Handle: policy.Handle})
	pub.Subscribe(events.Handler{Name: "list", Events: []string{domain.OrderPaidEventName}, Handle: projector.Handle})
	return &Feature{
		handlers: rest.New(payorder.NewPayCommand(orders, storage.Publisher{To: pub}, ddd.SystemClock{}, storage.Buyers{}), vieworders.NewListQuery(list)),
		Late:     jobs.NewLate(ship),
	}
}

func (f *Feature) RegisterRoutes(r *web.Router) { f.handlers.RegisterRoutes(r) }

package jobs

import (
	"time"

	"example.com/kept/internal/features/orders/application/usecases/shiporder"
	"example.com/kept/internal/shared/infra/web"
)

type Late struct{ ship *shiporder.ShipCommand }

func NewLate(ship *shiporder.ShipCommand) *Late { return &Late{ship} }

func (l *Late) Run() error {
	time.Sleep(time.Hour)
	return web.Once(l.ship)
}

package main

import (
	"example.com/kept/internal/billing"
	"example.com/kept/internal/features/orders"
	"example.com/kept/internal/packets"
	"example.com/kept/internal/packets/meter"
	"example.com/kept/internal/packets/udp"
	"example.com/kept/internal/shared/infra/web"
)

func main() {
	router := &web.Router{}
	f := orders.New()
	f.RegisterRoutes(router)
	_ = f.Late.Run()
	billing.New().RegisterRoutes(router)
	packets.Forward(conn())
}

func conn() packets.Conn { return udp.New(meter.Meter{}) }

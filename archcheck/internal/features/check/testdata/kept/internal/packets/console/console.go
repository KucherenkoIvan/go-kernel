// Package console is a way in: what it asks for is the logic itself, no adapter.
package console

import (
	"os"

	"example.com/kept/internal/packets"
)

type forwarder interface{ Forward() int }

type Console struct{ to forwarder }

func New(p *packets.Packets) *Console { return &Console{p} }

func (c *Console) Run() error {
	c.to.Forward()
	return os.WriteFile("forwarded", nil, 0o600)
}

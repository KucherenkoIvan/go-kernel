package udp

import "net"

// Meter is a port of the adapter's own.
type Meter interface{ Count(n int) }

type Conn struct{ meter Meter }

func New(m Meter) Conn { return Conn{m} }

func (u Conn) Read() []byte {
	c, err := net.Dial("udp", "localhost:9")
	if err != nil {
		return nil
	}
	defer c.Close()
	b := make([]byte, 1)
	n, _ := c.Read(b)
	u.meter.Count(n)
	return b[:n]
}

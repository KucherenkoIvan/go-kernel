// Package packets is logic outside the layers: it owns a port and nothing else.
//
//archcheck:ports-only a loop that moves packets has no aggregates
package packets

type Conn interface{ Read() []byte }

type Packets struct{ from Conn }

func New(from Conn) *Packets { return &Packets{from} }

func (p *Packets) Forward() int { return len(p.from.Read()) }

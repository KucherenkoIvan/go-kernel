// Package packets is logic outside the layers: it owns a port and nothing else.
package packets

type Conn interface{ Read() []byte }

func Forward(c Conn) int { return len(c.Read()) }

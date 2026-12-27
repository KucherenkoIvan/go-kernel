//archcheck:ports-only functions for anybody
package tools

import (
	"net"
	"os"
)

// Opener is a port, so this is logic too.
type Opener interface{ Open(name string) error }

func Print() { _, _ = net.Listen("tcp", ":0") } // want logic-reaches-host

func Each(all []*Opening) {}

type Opening struct{ By Opener }

var _ = os.Args

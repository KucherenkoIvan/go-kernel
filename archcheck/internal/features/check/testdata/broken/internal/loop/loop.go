// Package loop owns a port and knows who meets it.
//
//archcheck:ports-only logic outside the layers
//archcheck:ignore logic-reaches-host one about a package outside the layers doesn't hold in them
package loop

import (
	"net"

	"example.com/broken/internal/smtp" // want logic-imports-adapter
)

type Mailer interface{ Mail(text string) error }

//archcheck:ports-only it is no package, want exception-unneeded
func Run(m Mailer) {
	if m == nil {
		m = &smtp.Client{}
	}
	_ = m.Mail("hello")
	_, _ = net.Dial("tcp", "localhost:25")
}

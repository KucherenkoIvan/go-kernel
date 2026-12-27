// Package loop owns a port and knows who meets it.
package loop

import (
	"net"

	"example.com/broken/internal/smtp" // want logic-imports-adapter
)

type Mailer interface{ Mail(text string) error }

func Run(m Mailer) {
	if m == nil {
		m = &smtp.Client{}
	}
	_ = m.Mail("hello")
	_, _ = net.Dial("tcp", "localhost:25") // want logic-reaches-host
}

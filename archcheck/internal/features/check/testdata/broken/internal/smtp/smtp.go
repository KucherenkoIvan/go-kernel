//archcheck:ports-only the adapter of loop
//archcheck:domain-may-import no domain imports it, want exception-unneeded
package smtp

type Client struct{}

func (c *Client) Mail(string) error { return nil }

//archcheck:allow there is no such word, want exception-unneeded
func (c *Client) Open(string) error { return nil }

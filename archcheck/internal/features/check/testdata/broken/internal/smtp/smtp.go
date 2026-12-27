package smtp

type Client struct{}

func (c *Client) Mail(string) error { return nil }

func (c *Client) Open(string) error { return nil }

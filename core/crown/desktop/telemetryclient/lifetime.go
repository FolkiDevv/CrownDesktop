package telemetryclient

// Done closes on terminal client failure or shutdown. An unavailable view
// caused by a transient storage error does not terminate a live client.
func (c *Client) Done() <-chan struct{} { return c.ctx.Done() }

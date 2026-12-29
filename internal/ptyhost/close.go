package ptyhost

import "sync"

// closeOnce is how every handle in this package closes: a second close gets the first one's answer and does nothing.
//
// Closing a Windows handle twice can take down another handle that got the same number, and the whole host with it. A
// pty, a pipe and a client each have two ways to be closed: the owner, and whatever noticed a failure.
type closeOnce struct {
	once sync.Once
	fn   func() error
	err  error
}

func newCloser(fn func() error) *closeOnce { return &closeOnce{fn: fn} }

// Close runs the close once. A caller that loses the race waits for the winner and returns its result.
func (c *closeOnce) Close() error {
	c.once.Do(func() { c.err = c.fn() })
	return c.err
}

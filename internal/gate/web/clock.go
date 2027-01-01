// SPDX-License-Identifier: Apache-2.0

package web

import (
	"context"
	"sync"
	"time"
)

// clock is the context of a request with a time limit. It is not context.WithTimeout, since it
// stands still while the host is asked about a redirect: a person can take long to answer.
type clock struct {
	context.Context // that of the call
	done            chan struct{}
	leave           func() bool // forgets that context

	mu     sync.Mutex
	timer  *time.Timer
	end    time.Time     // while it goes
	left   time.Duration // while it stands still
	still  bool
	waited time.Duration
	err    error
}

// newClock starts a clock. Its stop has to be called.
func newClock(ctx context.Context, limit time.Duration) *clock {
	c := &clock{Context: ctx, done: make(chan struct{}), end: time.Now().Add(limit)}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timer = time.AfterFunc(limit, func() {
		c.over() // no guard: it only closes the channel
	})
	c.leave = context.AfterFunc(ctx, func() {
		c.stop(ctx.Err()) // no guard: the same
	})
	return c
}

// over is called by the timer, which can have been stopped too late for that.
func (c *clock) over() {
	c.mu.Lock()
	early := c.still || time.Now().Before(c.end)
	c.mu.Unlock()
	if !early {
		c.stop(context.DeadlineExceeded)
	}
}

// stop ends the context. Only the first error counts.
func (c *clock) stop(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		c.err = err
		c.timer.Stop()
		c.leave()
		close(c.done)
	}
}

// during runs f while the clock stands still. f gets the context of the call, and not the clock: a
// person may be given some time of their own, and context.WithTimeout leaves that to a parent with an
// earlier deadline.
func (c *clock) during(f func(ctx context.Context) error) error {
	c.mu.Lock()
	c.timer.Stop()
	from := time.Now()
	c.still, c.left = true, c.end.Sub(from)
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.waited += time.Since(from)
		c.still, c.end = false, time.Now().Add(c.left)
		if c.err == nil {
			c.timer.Reset(c.left)
		}
	}()
	return f(c.Context)
}

// Deadline is when the time is over, if nobody is asked before that.
func (c *clock) Deadline() (time.Time, bool) {
	c.mu.Lock()
	end := c.end
	if c.still {
		end = time.Now().Add(c.left)
	}
	c.mu.Unlock()
	if of, ok := c.Context.Deadline(); ok && of.Before(end) {
		end = of
	}
	return end, true
}

// Done is closed when the time is over, when the call ends, and by stop.
func (c *clock) Done() <-chan struct{} { return c.done }

// Err is context.DeadlineExceeded if the time is over.
func (c *clock) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

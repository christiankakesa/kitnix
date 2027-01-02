// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"context"
	"sync"
)

type lateContext struct {
	context.Context
	done chan struct{}
}

func (c *lateContext) Done() <-chan struct{} { return c.done }

func (c *lateContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// LateContext returns a context whose time is over when end is called.
func LateContext(parent context.Context) (ctx context.Context, end func()) {
	c := &lateContext{Context: parent, done: make(chan struct{})}
	return c, sync.OnceFunc(func() { close(c.done) })
}

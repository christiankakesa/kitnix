// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"errors"
	"runtime/metrics"
	"time"
)

// ErrMemory is the cause of a context that LimitMemory ended.
var ErrMemory = errors.New("too much memory")

type maxMemoryKey struct{}

// MaxMemory is the limit for LimitMemory that the program set for this call with
// Env.MaxMemory, or 0. It is for a program that uses much memory itself: Go
// cannot tell whose memory it is, so all of it counts.
func MaxMemory(ctx context.Context) uint64 {
	n, _ := ctx.Value(maxMemoryKey{}).(uint64)
	return n
}

// LimitMemory returns a context that ends when the memory in use grew by more
// than max bytes, for work whose size nobody can tell in advance. Go cannot
// recover from running out of memory: in kx mcp, that would end every other
// call, too. All the work of the process counts. The caller calls stop.
func LimitMemory(ctx context.Context, maxBytes uint64) (limited context.Context, stop func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	before := heap()
	go func() { // no guard: it only reads a number
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if heap() > before+maxBytes {
					cancel(ErrMemory)
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

// heap is the size of the objects in memory, garbage not yet removed included.
func heap() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return s[0].Value.Uint64()
}

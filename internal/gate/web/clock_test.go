// SPDX-License-Identifier: Apache-2.0

package web

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// The time limit does not go on while the host is asked, and goes on after that.
func TestClock(t *testing.T) {
	t.Parallel()
	type key struct{}
	for name, tt := range map[string]struct {
		run  func(c *clock, cancel context.CancelFunc)
		err  error
		ends time.Duration // from the start
	}{
		"nobody is asked": {func(*clock, context.CancelFunc) {}, context.DeadlineExceeded, 10 * time.Second},
		"asked once": {func(c *clock, _ context.CancelFunc) {
			time.Sleep(4 * time.Second)
			_ = c.during(func(context.Context) error { time.Sleep(time.Hour); return nil })
		}, context.DeadlineExceeded, time.Hour + 10*time.Second},
		"asked twice": {func(c *clock, _ context.CancelFunc) {
			for range 2 {
				time.Sleep(4 * time.Second)
				_ = c.during(func(context.Context) error { time.Sleep(time.Minute); return nil })
			}
		}, context.DeadlineExceeded, 2*time.Minute + 10*time.Second},
		"asked after the end": {func(c *clock, _ context.CancelFunc) {
			time.Sleep(11 * time.Second)
			_ = c.during(func(context.Context) error { time.Sleep(time.Minute); return nil })
		}, context.DeadlineExceeded, 10 * time.Second},
		"the call ends": {func(_ *clock, cancel context.CancelFunc) {
			time.Sleep(time.Second)
			cancel()
		}, context.Canceled, time.Second},
		"the call ends while the host is asked": {func(c *clock, cancel context.CancelFunc) {
			_ = c.during(func(context.Context) error { time.Sleep(time.Minute); cancel(); time.Sleep(time.Minute); return nil })
		}, context.Canceled, time.Minute},
		"stopped": {func(c *clock, _ context.CancelFunc) {
			c.stop(context.Canceled)
			c.stop(context.DeadlineExceeded)
		}, context.Canceled, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, 1))
				defer cancel()
				start := time.Now()
				c := newClock(ctx, 10*time.Second)
				if c.Err() != nil || c.Value(key{}) != 1 {
					t.Errorf("at the start: %v, %v", c.Err(), c.Value(key{}))
				}
				var host sync.WaitGroup
				defer host.Wait()
				host.Go(func() { tt.run(c, cancel) })
				child, stop := context.WithCancel(c)
				defer stop()
				<-child.Done()
				if took := time.Since(start); took != tt.ends || !errors.Is(c.Err(), tt.err) || !errors.Is(child.Err(), tt.err) || !errors.Is(context.Cause(child), tt.err) {
					t.Errorf("ended after %v with %v, %v and %v, want %v after %v", took, c.Err(), child.Err(), context.Cause(child), tt.err, tt.ends)
				}
			})
		})
	}
}

// Dialing divides the time that is left among the addresses of a server.
func TestClockDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		left := func(ctx context.Context) time.Duration {
			end, ok := ctx.Deadline()
			if !ok {
				t.Error("no deadline")
			}
			return time.Until(end)
		}
		c := newClock(t.Context(), 10*time.Second)
		defer c.stop(nil)
		time.Sleep(time.Second)
		if d := left(c); d != 9*time.Second {
			t.Errorf("%v left, want 9s", d)
		}
		_ = c.during(func(context.Context) error {
			time.Sleep(time.Hour)
			if d := left(c); d != 9*time.Second { //nolint:contextcheck // the test is about the clock itself
				t.Errorf("%v left while the host is asked, want 9s", d)
			}
			return nil
		})
		if d := left(c); d != 9*time.Second || c.waited != time.Hour {
			t.Errorf("%v left, and waited for %v; want 9s and 1h", d, c.waited)
		}
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		of := newClock(short, time.Minute)
		defer of.stop(nil)
		if d := left(of); d != time.Second {
			t.Errorf("%v left, want that of the call, 1s", d)
		}
	})
}

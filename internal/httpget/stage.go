// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http/httptrace"
	"sync/atomic"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
)

// stage is how far a request got.
type stage int32

const (
	stageStart     stage = iota
	stageResolving       // the name of the host is looked up
	stageDialing
	stageDialed // the server, or a proxy
	stageReady  // with TLS, if the URL has it
	stageAnswering
)

// progress follows a request, and the last one after redirects.
type progress struct{ at atomic.Int32 }

// reach notes a stage. Dials run side by side, and one that is slower must not
// take the request back.
func (p *progress) reach(s stage) {
	for {
		old := p.at.Load()
		if int32(s) <= old || p.at.CompareAndSwap(old, int32(s)) {
			return
		}
	}
}

func (p *progress) watch(ctx context.Context) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn:      func(string) { p.at.Store(int32(stageStart)) },
		DNSStart:     func(httptrace.DNSStartInfo) { p.reach(stageResolving) },
		ConnectStart: func(string, string) { p.reach(stageDialing) },
		ConnectDone: func(_, _ string, err error) {
			if err == nil {
				p.reach(stageDialed)
			}
		},
		GotConn:              func(httptrace.GotConnInfo) { p.reach(stageReady) },
		GotFirstResponseByte: func() { p.reach(stageAnswering) },
	})
}

// explain says what a request that ran out of time was waiting for, and what to
// do about it.
func (p *progress) explain() (what, next string) {
	const slow = "raise --timeout if the server is just slow"
	const down = "check the host and the port; the server may be down, or a firewall in the way"
	switch stage(p.at.Load()) {
	case stageResolving:
		return "the host name is not resolved", "check the host name and your network"
	case stageDialing:
		return "no connection to the server", down
	case stageDialed:
		return "connected, but the TLS handshake is not done", down
	case stageReady:
		return "connected, but the server sent nothing", slow + "; it may also ignore programs that are not browsers"
	case stageAnswering:
		return "the server began to answer, but its headers have no end", slow
	case stageStart:
	}
	return "", slow
}

// isTimeout says whether err is that of a request that ran out of time.
func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func timeoutErr(u string, timeout time.Duration, what, next string) error {
	if what != "" {
		what = ": " + what
	}
	return core.Errf(core.ExitTimeout, next, "%s: %s", u, fmt.Sprintf("no complete response after %s%s", timeout, what))
}

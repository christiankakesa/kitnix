// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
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
// do about it. Behind a proxy, the connection is one to the proxy, and what
// happens beyond it cannot be seen.
func (p *progress) explain(proxied bool) (what, next string) {
	const slow = "raise --timeout if the server is just slow"
	const down = "check the host and the port; the server may be down, or a firewall in the way"
	const proxy = "check the proxy (HTTP_PROXY, HTTPS_PROXY)"
	at := stage(p.at.Load())
	if proxied {
		switch at {
		case stageResolving:
			return "the host name of the proxy is not resolved", proxy
		case stageDialing:
			return "no connection to the proxy", proxy
		case stageDialed:
			return "connected to the proxy, but not through it to the server", proxy + " and the host"
		case stageReady:
			return "connected to the proxy, but no answer came", slow + ", or " + proxy
		case stageStart, stageAnswering:
		}
	}
	switch at {
	case stageResolving:
		return "the host name is not resolved", "check the host name and your network"
	case stageDialing:
		return "no connection to the server", down
	case stageDialed:
		return "connected, but the TLS handshake is not done", down
	case stageReady:
		return "connected, but the server sent nothing", slow + "; it may also ignore programs that are not browsers"
	case stageAnswering:
		return "the server began to answer, but did not finish its headers", slow
	case stageStart:
	}
	return "", slow
}

// hop names the URL that was asked for, and the one it led to if a request for
// that ran out of time.
func hop(first, last *http.Request) string {
	if last == first {
		return first.URL.String()
	}
	return first.URL.String() + " (redirected to " + last.URL.Redacted() + ")"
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
	return core.TimeErr(next, "", "%s: %s", u, fmt.Sprintf("no complete response after %s%s", timeout, what))
}

// overErr is the error of a request to u whose call is over, before the time of the request is.
func overErr(ctx context.Context, u, what string) error {
	if what == "" || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ctx.Err()
	}
	return &core.Error{Code: core.ExitTimeout, Msg: u + ": stopped before the end: " + what, Err: ctx.Err()}
}

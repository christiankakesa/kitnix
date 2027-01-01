// SPDX-License-Identifier: Apache-2.0

package kap_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/data"
	"github.com/christiankakesa/kitnix/kap/files"
)

// dataBox has the tools for data, and those for files.
func dataBox(t testing.TB, o kap.Options) *kap.Box {
	t.Helper()
	b, err := kap.New(o, data.All(), files.All())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// site is a server on this computer. It counts the connections to it.
type site struct {
	*httptest.Server
	connections atomic.Int32
}

func newSite(t testing.TB, h http.HandlerFunc) *site {
	t.Helper()
	s := new(site)
	s.Server = httptest.NewUnstartedServer(h)
	s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			s.connections.Add(1)
		}
	}
	s.Start()
	t.Cleanup(s.Close)
	return s
}

// goesTo answers /to?u=URL with a redirect to that URL, /hang never, and all else with the name.
func goesTo(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to":
			http.Redirect(w, r, r.URL.Query().Get("u"), http.StatusFound)
		case "/hang":
			<-r.Context().Done()
		default:
			fmt.Fprintf(w, "%s has %s\n", name, r.Header.Get("X-Key"))
		}
	}
}

func args(t testing.TB, v map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func get(t testing.TB, url string, more map[string]any) []byte {
	t.Helper()
	m := map[string]any{"method": "get", "url": url}
	for k, v := range more {
		m[k] = v
	}
	return args(t, m)
}

// Before the host has agreed, nobody gets a connection. Without a Check, nobody gets one at all.
func TestNetworkCheck(t *testing.T) {
	t.Parallel()
	s := newSite(t, goesTo("the server"))
	_, ws := workspace(t)
	socket := strings.Replace(s.URL, "http:", "ws:", 1)
	for name, tt := range map[string]struct {
		tool string
		args map[string]any
		want []string // kind, target, given
	}{
		"http": {"http", map[string]any{"method": "get", "url": s.URL + "/a?b#c", "out": "new.txt"},
			[]string{"network " + s.URL + "/a?b " + s.URL + "/a?b#c", "write " + filepath.Join(ws, "new.txt") + " new.txt"}},
		"another site": {"http", map[string]any{"method": "head", "url": s.URL, "header": []string{"Host: other.example"}},
			[]string{"network " + s.URL + " " + s.URL, "network http://other.example Host: other.example"}},
		"ws": {"ws", map[string]any{"url": socket + "/x", "send": []string{"$f"}, "rawfile": []string{"f=sub/b.txt"}},
			[]string{"network " + socket + "/x " + socket + "/x", "read " + filepath.Join(ws, "sub", "b.txt") + " sub/b.txt"}},
	} {
		var told []string
		no := errors.New("ask me later")
		b := dataBox(t, kap.Options{Dir: ws, Check: func(_ context.Context, c kap.Call) error {
			if c.Later || c.Name != tt.tool {
				t.Errorf("%s: told of %s, later: %v", name, c.Name, c.Later)
			}
			for _, a := range c.Access {
				told = append(told, fmt.Sprintf("%s %s %s", a.Kind, a.Target, a.Given))
			}
			return no
		}})
		if res := b.Do(t.Context(), tt.tool, args(t, tt.args)); res.Exit != 4 || !strings.Contains(res.Text, no.Error()) || !slices.Equal(told, tt.want) {
			t.Errorf("%s: exit %d, %s\ntold %q\nwant %q", name, res.Exit, res.Text, told, tt.want)
		}
		if _, err := b.Data(t.Context(), tt.tool, args(t, tt.args)); !errors.Is(err, no) {
			t.Errorf("%s: the error is %v", name, err)
		}
		if res := dataBox(t, kap.Options{Dir: ws}).Do(t.Context(), tt.tool, args(t, tt.args)); res.Exit != 4 || !strings.Contains(res.Text, "does not allow "+tt.tool+" to connect to servers") {
			t.Errorf("%s without a Check: exit %d, %s", name, res.Exit, res.Text)
		}
	}
	if n := s.connections.Load(); n != 0 {
		t.Errorf("%d connections", n)
	}
}

// The host is asked again when a server sends the call on to another one, and only then.
func TestRedirect(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	a, b, c := newSite(t, goesTo("a")), newSite(t, goesTo("b")), newSite(t, goesTo("c"))
	to := func(s *site, url string) string { return s.URL + "/to?u=" + strings.ReplaceAll(url, "&", "%26") }
	two := to(a, strings.ReplaceAll(to(b, c.URL), "?", "%3F"))
	for name, tt := range map[string]struct {
		url    string
		refuse string   // the address that the host does not agree to
		later  []string // the addresses that it is asked about
		exit   int
		text   string
	}{
		"none":              {a.URL + "/x", "", nil, 0, "a has 1"},
		"same server":       {to(a, "/x"), "", nil, 0, "a has 1"},
		"another":           {to(a, b.URL+"/x?y=z"), "", []string{b.URL + "/x?y=z"}, 0, "b has 1"},
		"there and back":    {to(a, strings.ReplaceAll(to(b, a.URL+"/x"), "?", "%3F")), "", []string{b.URL + "/to?u=" + a.URL + "/x"}, 0, "a has 1"},
		"two others":        {two, "", []string{b.URL + "/to?u=" + c.URL, c.URL}, 0, "c has 1"},
		"refused":           {to(a, b.URL+"/x"), b.URL + "/x", []string{b.URL + "/x"}, 4, "not followed: it redirects to " + b.URL + "/x: not there"},
		"the second":        {two, c.URL, []string{b.URL + "/to?u=" + c.URL, c.URL}, 4, "not followed: it redirects to " + c.URL + ": not there"},
		"a check that ends": {to(a, b.URL+"/panic"), "", []string{b.URL + "/panic"}, 4, "could not check the call: no idea"},
	} {
		first, last := b.connections.Load(), c.connections.Load()
		calls, later := 0, []string{}
		no := errors.New("not there")
		box := dataBox(t, kap.Options{Dir: ws, Check: func(ctx context.Context, call kap.Call) error {
			calls++
			if !call.Later {
				return nil
			}
			if len(call.Access) != 1 || call.Name != "http" || len(call.Args) == 0 || ctx.Err() != nil {
				t.Errorf("%s: told %+v", name, call)
			}
			at := call.Access[0]
			if at.Kind != kap.Network || at.Given != at.Target || at.Inside {
				t.Errorf("%s: told %+v", name, at)
			}
			later = append(later, at.Target)
			if strings.HasSuffix(at.Target, "/panic") {
				panic("no idea")
			}
			if at.Target == tt.refuse {
				return no
			}
			return nil
		}})
		call := get(t, tt.url, map[string]any{"header": []string{"X-Key: 1"}})
		res := box.Do(t.Context(), "http", call)
		if res.Exit != tt.exit || !strings.Contains(res.Text, tt.text) || !slices.Equal(later, tt.later) || calls != 1+len(tt.later) {
			t.Errorf("%s: exit %d, %s\nasked %d times, later about %q", name, res.Exit, res.Text, calls, later)
		}
		if tt.exit == 0 {
			continue
		}
		if tt.refuse != c.URL && b.connections.Load() != first || c.connections.Load() != last {
			t.Errorf("%s: there was a connection to a server that the host did not agree to", name)
		}
		var e *kap.Error
		if _, err := box.Data(t.Context(), "http", call); !errors.As(err, &e) || e.Exit != 4 || tt.refuse != "" && !errors.Is(err, no) {
			t.Errorf("%s: the error is %v", name, err)
		}
	}
}

// A server that sends the call on gets none of it to another one that the host does not know of.
func TestRedirectTellsNoMore(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	var got []string // what b gets
	b := newSite(t, func(_ http.ResponseWriter, r *http.Request) {
		got = append(got, fmt.Sprintf("Host %s, Referer %q", r.Host, r.Header.Get("Referer")))
	})
	a := newSite(t, goesTo("a"))
	name := strings.TrimPrefix(b.URL, "http://")
	for _, tt := range []struct {
		to     string
		header []string
		want   string
	}{
		{b.URL + "/x", nil, `Referer ""`},
		{b.URL + "/x", []string{"Referer: http://mine.example/"}, `Referer "http://mine.example/"`},
		{"//" + name + "/x", []string{"Host: other.example"}, `Referer ""`},
	} {
		got = nil
		var later []string
		box := dataBox(t, kap.Options{Dir: ws, Check: func(ctx context.Context, c kap.Call) error {
			if c.Later {
				for _, a := range c.Access {
					later = append(later, a.Target)
				}
				if httptrace.ContextClientTrace(ctx) != nil {
					t.Error("a request of the Check would be taken for one of the call")
				}
			}
			return nil
		}})
		res := box.Do(t.Context(), "http", get(t, a.URL+"/to?key=K123&u="+tt.to, map[string]any{"header": tt.header}))
		if want := "Host " + name + ", " + tt.want; res.Exit != 0 || !slices.Equal(got, []string{want}) || !slices.Equal(later, []string{b.URL + "/x"}) {
			t.Errorf("%s with %q: exit %d, the server got %q, want %q; the host is asked about %q", tt.to, tt.header, res.Exit, got, want, later)
		}
	}
}

// Nothing that a server does keeps a call, or takes the host for more than it is.
func TestHostileServer(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	b := newSite(t, goesTo("b"))
	a := newSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/to" {
			http.Redirect(w, r, r.URL.Query().Get("u"), http.StatusFound)
			return
		}
		c, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		answer := map[string]string{
			"/switch":  "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: x\r\n\r\n",
			"/endless": "HTTP/1.1 302 Found\r\nLocation: " + r.URL.Query().Get("u") + "\r\nTransfer-Encoding: chunked\r\n\r\n1\r\na\r\n",
			"/again":   "HTTP/1.1 302 Found\r\nLocation: /again\r\nTransfer-Encoding: chunked\r\n\r\n1\r\na\r\n",
			"/half":    "HTTP/1.1 200 OK\r\nContent-Length: 9\r\n\r\nabc",
		}[r.URL.Path]
		_, _ = io.WriteString(c, answer)
		_, _ = io.Copy(io.Discard, c) // until the client gives up
	})
	ended, over := ": stopped before the end: ", 300*time.Millisecond
	for name, tt := range map[string]struct {
		tool  string
		args  map[string]any
		no    bool // the host does not agree to go on
		limit time.Duration
		later int
		exit  int
		text  string
	}{
		"another protocol":                 {"http", map[string]any{"method": "get", "url": a.URL + "/switch"}, false, 0, 0, 7, "another protocol than HTTP (status 101)"},
		"another protocol for head":        {"http", map[string]any{"method": "head", "url": a.URL + "/switch"}, false, 0, 0, 7, "another protocol"},
		"another protocol without a limit": {"http", map[string]any{"method": "get", "url": a.URL + "/switch", "timeout": "0"}, false, 0, 0, 7, "another protocol"},
		"another protocol after a page":    {"http", map[string]any{"method": "get", "url": a.URL + "/to?u=/switch"}, false, 0, 0, 7, "(redirected to " + a.URL + "/switch): the server goes on with another protocol"},
		"a page with no end, refused":      {"http", map[string]any{"method": "get", "url": a.URL + "/endless?u=" + b.URL + "/x"}, true, 0, 1, 4, "not followed: it redirects to " + b.URL + "/x: no"},
		"a page with no end, agreed":       {"http", map[string]any{"method": "get", "url": a.URL + "/endless?u=" + b.URL + "/x"}, false, 0, 1, 0, "b has"},
		"pages with no end, in a circle":   {"http", map[string]any{"method": "get", "url": a.URL + "/again"}, false, 0, 0, 7, "more than 5 redirects"},
		"a page with no end, to a file":    {"http", map[string]any{"method": "get", "url": a.URL + "/endless?u=ftp://127.0.0.1/x"}, false, 0, 0, 7, `unsupported protocol scheme "ftp"`},
		"to a file":                        {"http", map[string]any{"method": "get", "url": a.URL + "/to?u=ftp://127.0.0.1/x"}, false, 0, 0, 7, `unsupported protocol scheme "ftp"`},
		"the host ends it":                 {"http", map[string]any{"method": "get", "url": a.URL + "/silent"}, false, over, 0, 6, ended + "connected, but the server sent nothing"},
		"the host ends it in the body":     {"http", map[string]any{"method": "get", "url": a.URL + "/half"}, false, over, 0, 6, ended + "200 OK and 3 B of the body arrived"},
		"the host ends ws in the greeting": {"ws", map[string]any{"url": strings.Replace(a.URL, "http", "ws", 1) + "/silent"}, false, over, 0, 6, "stopped before the end"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			later := 0
			box := dataBox(t, kap.Options{Dir: ws, Check: func(_ context.Context, c kap.Call) error {
				if !c.Later {
					return nil
				}
				later++
				if tt.no {
					return errors.New("no")
				}
				return nil
			}})
			ctx := t.Context()
			if tt.limit > 0 {
				c, cancel := context.WithTimeoutCause(ctx, tt.limit, errors.New("a secret of the host"))
				defer cancel()
				ctx = c
			}
			began := time.Now()
			done := make(chan kap.Result, 1)
			go func() { done <- box.Do(ctx, tt.tool, args(t, tt.args)) }()
			select {
			case res := <-done:
				if res.Exit != tt.exit || !strings.Contains(res.Text, tt.text) || later != tt.later || strings.Contains(res.Text, "secret") || strings.Contains(res.Text, "--timeout") {
					t.Errorf("exit %d, asked again %d times, %s", res.Exit, later, res.Text)
				}
				if took := time.Since(began); took > 10*time.Second {
					t.Errorf("it took %v", took)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("the call does not end")
			}
		})
	}
}

// When the call is over, ws does not wait for the server to say goodbye.
func TestWebSocketEnds(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	done := make(chan struct{})
	defer close(done)
	s := newSite(t, websocket.Server{Handler: func(c *websocket.Conn) {
		_ = websocket.Message.Send(c, `{"id": 12345}`)
		<-done // and it never answers
	}}.ServeHTTP)
	b := dataBox(t, kap.Options{Dir: ws, Check: all})
	for name, tt := range map[string]struct {
		more map[string]any
		exit int
		text string
	}{
		"still waiting":     {map[string]any{"count": 2}, 6, "stopped before the end, still waiting for more messages"},
		"during the end":    {map[string]any{"count": 1}, 0, "received 1 message"},
		"with a query left": {map[string]any{"count": 2, "jq": ".id + 1"}, 6, "12346"},
		"and then a query":  {map[string]any{"count": 1, "jq": ".id + 1"}, 0, "12346"},
	} {
		tt.more["url"] = strings.Replace(s.URL, "http", "ws", 1)
		least, text := time.Hour, ""
		for range 10 { // a busy computer can be slow, but not each time
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			began := time.Now()
			res := b.Do(ctx, "ws", args(t, tt.more))
			cancel()
			if res.Exit == tt.exit && strings.Contains(res.Text, tt.text) && !strings.Contains(res.Text, "timed out") {
				least = min(least, time.Since(began))
			}
			if text = res.Text; least < time.Second {
				break
			}
		}
		if least >= time.Second {
			t.Errorf("%s: it took %v at least, %s", name, least, text)
		}
	}
}

// The time in which the host is asked does not count, and all the other time does.
func TestTimeStandsStill(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	a, b := newSite(t, goesTo("a")), newSite(t, goesTo("b"))
	slow := func(ctx context.Context, c kap.Call) error {
		if c.Later {
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-ctx.Done():
			}
		}
		return nil
	}
	box := dataBox(t, kap.Options{Dir: ws, Check: slow})
	call := func(path string) []byte { return get(t, a.URL+"/to?u="+b.URL+path, map[string]any{"timeout": "700ms"}) }

	got, err := kap.DataAs[struct{ MS int }](t.Context(), box, "http", call("/x"))
	if err != nil || got.MS >= 700 {
		t.Errorf("a slow answer: %v, %d ms", err, got.MS)
	}
	began := time.Now()
	if res := box.Do(t.Context(), "http", call("/hang")); res.Exit != 6 || !strings.Contains(res.Text, "no complete response after 700ms") || time.Since(began) > 10*time.Second {
		t.Errorf("a server that hangs after that: exit %d after %v, %s", res.Exit, time.Since(began), res.Text)
	}

	// A Check can have a time limit of its own, which is longer than what is left for the request.
	own := dataBox(t, kap.Options{Dir: ws, Check: func(ctx context.Context, c kap.Call) error {
		if end, ok := ctx.Deadline(); ok {
			t.Errorf("the Check gets a deadline in %v, which the call does not have", time.Until(end))
			return nil
		}
		if !c.Later {
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		<-ctx.Done()
		return fmt.Errorf("nobody has answered: %w", ctx.Err())
	}})
	if res := own.Do(t.Context(), "http", call("/x")); res.Exit != 4 || !strings.Contains(res.Text, "nobody has answered") {
		t.Errorf("nobody answers: exit %d, %s", res.Exit, res.Text)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	before := b.connections.Load()
	if _, err := box.Data(ctx, "http", call("/x")); !errors.Is(err, context.DeadlineExceeded) || b.connections.Load() != before {
		t.Errorf("the call ends while the host is asked: %v, %d connections", err, b.connections.Load()-before)
	}
	ctx, cancel = context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, cancel)
	if _, err := box.Data(ctx, "http", call("/x")); !errors.Is(err, context.Canceled) || b.connections.Load() != before {
		t.Errorf("the call is stopped while the host is asked: %v, %d connections", err, b.connections.Load()-before)
	}
}

// Calls that run at the same time ask for themselves: what one of them may, the other may not.
func TestRedirectsAtOnce(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	a, b := newSite(t, goesTo("a")), newSite(t, goesTo("b"))
	box := dataBox(t, kap.Options{Dir: ws, Check: func(_ context.Context, c kap.Call) error {
		if c.Later && strings.HasSuffix(c.Access[0].Target, "/no") {
			return errors.New("not there")
		}
		return nil
	}})
	var all sync.WaitGroup
	for i := range 16 {
		all.Go(func() {
			path, exit := "/yes", 0
			if i%2 == 1 {
				path, exit = "/no", 4
			}
			if res := box.Do(t.Context(), "http", get(t, a.URL+"/to?u="+b.URL+path, nil)); res.Exit != exit {
				t.Errorf("%s: exit %d, %s", path, res.Exit, res.Text)
			}
		})
	}
	all.Wait()
}

// ws follows no redirect, and the same Box can read its messages.
func TestWebSocket(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	other := newSite(t, goesTo("other"))
	talk := websocket.Server{Handler: func(c *websocket.Conn) {
		for i := range 300 {
			if websocket.Message.Send(c, fmt.Sprintf("message %d", i)) != nil {
				return
			}
		}
	}}
	s := newSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/to" {
			http.Redirect(w, r, other.URL, http.StatusFound)
			return
		}
		talk.ServeHTTP(w, r)
	})
	asked := 0
	b := dataBox(t, kap.Options{Dir: ws, LogDir: t.TempDir(), Check: func(_ context.Context, c kap.Call) error {
		asked++
		if a := c.Access[0]; c.Name != "ws" && !a.Inside {
			return fmt.Errorf("%s is not inside", a.Given)
		}
		return nil
	}})
	url := strings.Replace(s.URL, "http:", "ws:", 1)
	if res := b.Do(t.Context(), "ws", args(t, map[string]any{"url": url + "/to"})); res.Exit != 7 || asked != 1 || other.connections.Load() != 0 {
		t.Errorf("a redirect: exit %d, asked %d times, %d connections to the other server; %s", res.Exit, asked, other.connections.Load(), res.Text)
	}
	res := b.Do(t.Context(), "ws", args(t, map[string]any{"url": url, "count": 300, "limit": 20}))
	log := regexp.MustCompile(`kx read (\S+\.log)`).FindStringSubmatch(res.Text)
	if res.Exit != 0 || log == nil {
		t.Fatalf("exit %d, no log in\n%s", res.Exit, res.Text)
	}
	if runtime.GOOS == "windows" {
		return // the path is quoted there
	}
	if res := b.Do(t.Context(), "read", args(t, map[string]any{"file": log[1]})); res.Exit != 0 || !strings.Contains(res.Text, "message 7\n") {
		t.Errorf("the log: exit %d, %s", res.Exit, res.Text)
	}
}

// The proxy is that of Options.Env, and not that of the process.
func TestProxy(t *testing.T) {
	_, ws := workspace(t)
	host := newSite(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "the proxy of the host") })
	own := newSite(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "asked for", r.URL) })
	t.Setenv("HTTP_PROXY", host.URL)
	for name, tt := range map[string]struct {
		env  []string
		want string
	}{
		"nil":   {nil, ""},
		"empty": {[]string{}, ""},
		"own":   {[]string{"HTTP_PROXY=" + own.URL}, "asked for http://name.invalid/x"},
		"bad":   {[]string{"HTTP_PROXY=http://me:sec%ret@127.0.0.1:1"}, "the address of the proxy in the environment cannot be read"},
	} {
		res := dataBox(t, kap.Options{Dir: ws, Check: all, Env: tt.env}).Do(t.Context(), "http", get(t, "http://name.invalid/x", map[string]any{"timeout": "5s"}))
		if !strings.Contains(res.Text, tt.want) || tt.want == "" && res.Exit == 0 {
			t.Errorf("%s: exit %d, %s", name, res.Exit, res.Text)
		}
	}
	if host.connections.Load() != 0 {
		t.Error("a request went to the proxy of the host")
	}
}

// The end of the call is not told as that of the query, which a model could raise.
func TestHostEndsAQuery(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	if err := os.WriteFile(filepath.Join(ws, "a.json"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := dataBox(t, kap.Options{Dir: ws})
	res := untilStarted(func(limit time.Duration) kap.Result {
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		return b.Do(ctx, "json", args(t, map[string]any{"file": "a.json", "query": "last(range(1e12))"}))
	})
	if res.Exit != 6 || !strings.Contains(res.Text, "the time for this call was over\nnext: narrow the query") || strings.Contains(res.Text, "--timeout") {
		t.Errorf("exit %d, %s", res.Exit, res.Text)
	}
}

// untilStarted makes a call with more and more time, until that was enough for the query or the program of
// the call to start: on a busy computer this can take long.
func untilStarted(call func(limit time.Duration) kap.Result) kap.Result {
	for limit := 300 * time.Millisecond; ; limit *= 4 {
		res := call(limit)
		tooSoon := strings.Contains(res.Text, " before ") && !strings.Contains(res.Text, "the time for this call was over")
		if !tooSoon || limit > time.Minute {
			return res
		}
	}
}

func TestMaxMemory(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	if err := os.WriteFile(filepath.Join(ws, "a.json"), []byte("[1, 2]"), 0o600); err != nil {
		t.Fatal(err)
	}
	call := args(t, map[string]any{"file": "a.json", "query": "[range(3000000)] | length"})
	if res := dataBox(t, kap.Options{Dir: ws, MaxMemory: 1 << 20}).Do(t.Context(), "json", call); res.Exit != 8 || strings.Contains(res.Text, "KX_MAX_MEMORY") {
		t.Errorf("with 1 MB: exit %d, %s", res.Exit, res.Text)
	}
	if res := dataBox(t, kap.Options{Dir: ws}).Do(t.Context(), "json", call); res.Exit != 0 || !strings.Contains(res.Text, "3000000") {
		t.Errorf("as kx: exit %d, %s", res.Exit, res.Text)
	}
}

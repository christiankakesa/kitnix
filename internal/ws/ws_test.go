// SPDX-License-Identifier: Apache-2.0

package ws_test

import (
	"bufio"
	"crypto/sha1" //nolint:gosec // the handshake of RFC 6455
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// raw upgrades by hand and gives the connection to h, for what a normal
// server never sends.
func raw(h func(c net.Conn, br *bufio.Reader)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			panic(err)
		}
		defer func() { _ = c.Close() }()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // see the import
		// The first frame may come in the same packet as the handshake.
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
			base64.StdEncoding.EncodeToString(sum[:]))
		h(flushed{c, rw.Writer}, rw.Reader)
	}
}

// flushed writes the handshake together with the first frame.
type flushed struct {
	net.Conn
	w *bufio.Writer
}

func (f flushed) Write(b []byte) (int, error) {
	n, err := f.w.Write(b)
	if err == nil {
		err = f.w.Flush()
	}
	return n, err
}

// readClient reads one masked client frame of less than 126 bytes.
func readClient(br *bufio.Reader) (op byte, payload string) {
	h := make([]byte, 6)
	if _, err := io.ReadFull(br, h); err != nil || h[1]&0x80 == 0 {
		return 0, ""
	}
	p := make([]byte, h[1]&0x7f)
	_, _ = io.ReadFull(br, p)
	for i := range p {
		p[i] ^= h[2+i&3]
	}
	return h[0] & 0x0f, string(p)
}

func server(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	// golang.org/x/net/websocket is an implementation kx did not write.
	handle := func(path string, h func(c *websocket.Conn)) {
		mux.Handle(path, websocket.Server{Handler: h})
	}
	handle("/echo", func(c *websocket.Conn) { _, _ = io.Copy(c, c) })
	// Like DevTools: events come between a call and its answer.
	handle("/devtools/page/1", func(c *websocket.Conn) {
		for {
			var call struct {
				ID int `json:"id"`
			}
			if websocket.JSON.Receive(c, &call) != nil {
				return
			}
			_, _ = io.WriteString(c, `{"method":"Page.loaded","params":{}}`)
			if call.ID == 13 {
				_, _ = io.WriteString(c, `{"id":13,"error":{"code":-32601,"message":"no such method"}}`)
				continue
			}
			_, _ = fmt.Fprintf(c, `{"id":%d,"result":{"value":"Title"}}`, call.ID)
			_, _ = io.WriteString(c, `{"method":"Page.idle","params":{}}`)
		}
	})
	// Work takes time here: "slow" is answered after a pause, during which any
	// other message overtakes it. "shot" tells what was done before it.
	handle("/steps", func(c *websocket.Conn) {
		var mu sync.Mutex
		done := []string{}
		for {
			var call struct {
				ID     any    `json:"id"`
				Method string `json:"method"`
			}
			if websocket.JSON.Receive(c, &call) != nil {
				return
			}
			reply := func(more string) {
				id, _ := json.Marshal(call.ID)
				_, _ = fmt.Fprintf(c, `{"id":%s,%s}`, id, more)
			}
			mu.Lock()
			switch call.Method {
			case "slow":
				// A request of the server with the same id is not the reply.
				_, _ = io.WriteString(c, `{"id":1,"method":"ping"}`)
				time.AfterFunc(300*time.Millisecond, func() {
					mu.Lock()
					defer mu.Unlock()
					done = append(done, "slow")
					reply(`"error":null,"result":"slow"`)
				})
			case "note":
				done = append(done, "note")
			case "bad":
				reply(`"error":{"message":"no such method"}`)
			case "never":
			// The page is loaded some time after the reply, or before it.
			case "click":
				reply(`"result":{}`)
				time.AfterFunc(300*time.Millisecond, func() {
					mu.Lock()
					defer mu.Unlock()
					done = append(done, "loaded")
					_, _ = io.WriteString(c, `{"method":"loaded"}`)
				})
			case "reload":
				done = append(done, "loaded")
				_, _ = io.WriteString(c, `{"method":"loaded"}`)
				reply(`"result":{}`)
			case "crash":
				_, _ = io.WriteString(c, `{"method":"loaded"}`)
				reply(`"error":{"message":"crashed"}`)
			case "bye":
				mu.Unlock()
				return
			default:
				b, _ := json.Marshal(done)
				reply(`"result":` + string(b))
			}
			mu.Unlock()
		}
	})
	handle("/many", func(c *websocket.Conn) {
		for i := range 500 {
			_, _ = fmt.Fprintf(c, `{"n":%d}`, i+1)
		}
		_, _ = io.Copy(io.Discard, c)
	})
	handle("/big", func(c *websocket.Conn) {
		_, _ = io.WriteString(c, `{"data":"`+strings.Repeat("x", 3<<20)+`"}`)
		_, _ = io.Copy(io.Discard, c)
	})
	handle("/binary", func(c *websocket.Conn) {
		_ = websocket.Message.Send(c, []byte{0, 1, 2})
		_, _ = io.WriteString(c, "text")
		_, _ = io.Copy(io.Discard, c)
	})
	handle("/headers", func(c *websocket.Conn) {
		h := c.Request().Header
		_ = websocket.JSON.Send(c, map[string]any{"origin": h.Values("Origin"), "test": h.Get("X-Test"), "agent": strings.HasPrefix(h.Get("User-Agent"), "kx/")})
	})
	mux.HandleFunc("/fragments", raw(func(c net.Conn, br *bufio.Reader) {
		// "Hello" in two frames, with a ping between them.
		_, _ = c.Write([]byte("\x01\x03Hel\x89\x02hi\x80\x02lo"))
		op, p := readClient(br)
		_, _ = c.Write(append([]byte{0x81, byte(2 + len(p))}, fmt.Sprintf("%x %s", op, p)...))
		_, _ = io.Copy(io.Discard, br)
	}))
	mux.HandleFunc("/bye", raw(func(c net.Conn, br *bufio.Reader) {
		_, _ = c.Write([]byte("\x81\x02hi"))
		reason := binary.BigEndian.AppendUint16(nil, 1008)
		reason = append(reason, "no token"...)
		_, _ = c.Write(append([]byte{0x88, byte(len(reason))}, reason...))
		_, _ = io.Copy(io.Discard, br)
	}))
	mux.HandleFunc("/end", raw(func(c net.Conn, br *bufio.Reader) {
		_, _ = c.Write([]byte("\x81\x02hi\x88\x02\x03\xe8"))
		_, _ = io.Copy(io.Discard, br)
	}))
	mux.HandleFunc("/lost", raw(func(c net.Conn, _ *bufio.Reader) { _, _ = c.Write([]byte("\x81\x05he")) }))
	mux.HandleFunc("/masked", raw(func(c net.Conn, _ *bufio.Reader) { _, _ = c.Write([]byte("\x81\x81\x00\x00\x00\x00a")) }))
	mux.HandleFunc("/devtools/page/gone", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "No such target id: gone", http.StatusInternalServerError)
	})
	mux.HandleFunc("/forbidden", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "who are you?", http.StatusForbidden) })
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/echo", http.StatusFound) })
	mux.HandleFunc("/page", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>hello</html>") })
	mux.HandleFunc("/fake", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Upgrade", "websocket")
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Sec-WebSocket-Accept", "bm90IHRoaXM=")
		w.WriteHeader(http.StatusSwitchingProtocols)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return strings.Replace(srv.URL, "http", "ws", 1)
}

func TestGolden(t *testing.T) {
	u := server(t)
	call := `{"id":1,"method":"Runtime.evaluate"}`
	slow, shot := `{"id":1,"method":"slow"}`, `{"id":9,"method":"shot"}`
	click, loaded := `{"id":2,"method":"click"}`, `=.method == "loaded"`
	cases := []testutil.Case{
		{Name: "wait", Args: []string{"ws", u + "/steps", "--wait", "-s", slow, "-s", shot}},
		{Name: "wait_until_jq", Args: []string{"ws", u + "/steps", "--wait", "-s", slow, "-s", shot, "-u", ".id == 9", "--jq", ".result", "-q"}},
		{Name: "wait_without_id", Args: []string{"ws", u + "/steps", "--wait", "-s", slow, "-s", `{"method":"note"}`, "-s", shot, "-u", ".id == 9", "--jq", ".result", "-q"}},
		{Name: "wait_last_without_id", Args: []string{"ws", u + "/steps", "--wait", "-s", slow, "-s", `{"method":"note"}`}},
		{Name: "wait_text_id", Args: []string{"ws", u + "/steps", "--wait", "-s", `{"id":"a","method":"slow"}`, "-s", `{"id":"b","method":"shot"}`, "--jq", ".result"}},
		{Name: "wait_until_early", Args: []string{"ws", u + "/steps", "--wait", "-s", slow, "-s", shot, "-u", `.method == "ping"`}},
		{Name: "wait_count", Args: []string{"ws", u + "/steps", "--wait", "-s", slow, "-s", shot, "-n", "1"}},
		{Name: "wait_error", Args: []string{"ws", u + "/steps", "--wait", "-s", `{"id":1,"method":"bad"}`, "-s", shot, "-u", ".id == 9", "--jq", ".result", "-q", "-o", "shot.txt"}},
		{Name: "wait_error_early", Args: []string{"ws", u + "/steps", "--wait", "-s", slow, "-s", `{"id":2,"method":"bad"}`, "-s", shot, "-u", ".id == 1"}},
		{Name: "wait_error_last", Args: []string{"ws", u + "/steps", "--wait", "-s", slow, "-s", `{"id":2,"method":"bad"}`}},
		{Name: "wait_timeout", Args: []string{"ws", u + "/steps", "--wait", "-s", `{"id":4,"method":"never"}`, "-s", shot, "-u", ".id == 9", "-t", "2s"}},
		{Name: "wait_timeout_last", Args: []string{"ws", u + "/steps", "--wait", "-s", `{"id":4,"method":"never"}`, "-t", "2s"}},
		{Name: "wait_timeout_until", Args: []string{"ws", u + "/steps", "--wait", "-s", shot, "-u", ".id == 7", "-t", "2s"}},
		{Name: "wait_timeout_early", Args: []string{"ws", u + "/steps", "--wait", "-s", slow, "-s", `{"id":4,"method":"never"}`, "-s", shot, "-u", ".id == 1", "-t", "2s"}},
		{Name: "wait_listen_timeout", Args: []string{"ws", u + "/steps", "--wait", "-s", `{"id":4,"method":"never"}`, "-s", shot, "-n", "0", "-t", "2s"}},
		{Name: "wait_listen_closed", Args: []string{"ws", u + "/steps", "--wait", "-s", `{"id":4,"method":"bye"}`, "-s", shot, "-n", "0"}},
		{Name: "wait_closed", Args: []string{"ws", u + "/steps", "--wait", "-s", `{"id":4,"method":"bye"}`, "-s", shot}},
		{Name: "wait_no_id", Args: []string{"ws", u + "/steps", "--wait", "-s", "hello"}},
		{Name: "wait_no_send", Args: []string{"ws", u + "/steps", "--wait"}},
		{Name: "wait_for", Args: []string{"ws", u + "/steps", "-s", click, "-s", shot, "--wait-for", "1" + loaded}},
		{Name: "wait_for_before_reply", Args: []string{"ws", u + "/steps", "-s", `{"id":2,"method":"reload"}`, "-s", shot, "--wait-for", "1" + loaded}},
		// The event of the first click is not taken for that of the second.
		{Name: "wait_for_twice", Args: []string{"ws", u + "/steps", "-s", click, "-s", `{"id":3,"method":"click"}`, "-s", shot, "--wait-for", "1" + loaded, "--wait-for", "2" + loaded, "--jq", "select(.id == 9).result"}},
		{Name: "wait_for_until", Args: []string{"ws", u + "/steps", "-s", click, "-s", shot, "--wait-for", "1" + loaded, "-u", ".id == 9", "--jq", ".result"}},
		{Name: "wait_for_until_early", Args: []string{"ws", u + "/steps", "-s", click, "-s", shot, "--wait-for", "1" + loaded, "-u", ".id == 2"}},
		{Name: "wait_for_without_id", Args: []string{"ws", u + "/steps", "-s", `{"method":"click"}`, "-s", shot, "--wait-for", "1" + loaded}},
		{Name: "wait_for_last", Args: []string{"ws", u + "/steps", "--wait", "-s", shot, "-s", click, "--wait-for", "2" + loaded}},
		{Name: "wait_for_error", Args: []string{"ws", u + "/steps", "-s", `{"id":1,"method":"bad"}`, "-s", shot, "--wait-for", "1" + loaded}},
		{Name: "wait_for_error_last", Args: []string{"ws", u + "/steps", "-s", `{"id":1,"method":"bad"}`, "--wait-for", "1" + loaded}},
		{Name: "wait_for_error_after", Args: []string{"ws", u + "/steps", "-s", `{"id":1,"method":"crash"}`, "--wait-for", "1" + loaded}},
		{Name: "wait_for_timeout", Args: []string{"ws", u + "/steps", "-s", slow, "-s", shot, "--wait-for", "1" + loaded, "-t", "2s"}},
		{Name: "wait_for_timeout_both", Args: []string{"ws", u + "/steps", "-s", `{"id":4,"method":"never"}`, "-s", shot, "--wait-for", "1" + loaded, "-t", "2s"}},
		{Name: "wait_for_last_until", Args: []string{"ws", u + "/steps", "-s", click, "--wait-for", "1" + loaded, "-u", ".id == 2"}},
		{Name: "wait_for_no_number", Args: []string{"ws", u + "/steps", "-s", click, "--wait-for", `.method == "loaded"`}},
		{Name: "wait_for_no_condition", Args: []string{"ws", u + "/steps", "-s", click, "--wait-for", "1="}},
		{Name: "wait_for_no_such_send", Args: []string{"ws", u + "/steps", "-s", click, "--wait-for", "2" + loaded}},
		{Name: "wait_for_no_send", Args: []string{"ws", u + "/steps", "--wait-for", "1" + loaded, "-n", "1"}},
		{Name: "wait_for_same_send", Args: []string{"ws", u + "/steps", "-s", click, "-s", shot, "--wait-for", "1" + loaded, "--wait-for", "1=.x"}},
		{Name: "wait_for_bad_jq", Args: []string{"ws", u + "/steps", "-s", click, "--wait-for", "1=.method =="}},
		{Name: "answer", Args: []string{"ws", u + "/echo", "-s", "hello"}},
		{Name: "answers", Args: []string{"ws", u + "/echo", "-s", "one", "-s", "two\nlines"}},
		{Name: "until", Args: []string{"ws", u + "/devtools/page/1", "-s", call, "-u", ".id == 1"}},
		{Name: "until_jq", Args: []string{"ws", u + "/devtools/page/1", "-s", call, "-u", ".id == 1", "--jq", ".result.value", "-r"}},
		{Name: "until_jq_error_reply", Args: []string{"ws", u + "/devtools/page/1", "-s", `{"id":13}`, "-u", ".id == 13", "--jq", ".result.value"}},
		{Name: "jq_some_not_json", Args: []string{"ws", u + "/echo", "-s", "hello", "-s", `{"a":1}`, "--jq", ".a"}},
		{Name: "save_nothing", Args: []string{"ws", u + "/devtools/page/1", "-s", `{"id":13}`, "-u", ".id == 13", "--jq", ".result.value", "-o", "no.txt"}},
		{Name: "save_results", Args: []string{"ws", u + "/many", "-n", "3", "--jq", ".n", "-o", "n.txt"}},
		{Name: "save_base64", Args: []string{"ws", u + "/echo", "-s", `{"d":"AP+A"}`, "--jq", ".d", "--base64", "-o", "d.bin"}},
		{Name: "save_not_base64", Args: []string{"ws", u + "/echo", "-s", `{"d":"no!"}`, "--jq", ".d", "--base64", "-o", "e.bin"}},
		{Name: "save_base64_number", Args: []string{"ws", u + "/echo", "-s", `{"d":1234}`, "--jq", ".d", "--base64", "-o", "e.bin"}},
		{Name: "base64_alone", Args: []string{"ws", u + "/echo", "-s", "x", "--base64"}},
		{Name: "quiet", Args: []string{"ws", u + "/devtools/page/1", "-s", call, "-u", ".id == 1", "--jq", ".result.value", "-r", "-q"}},
		{Name: "quiet_no_result", Args: []string{"ws", u + "/devtools/page/1", "-s", `{"id":13}`, "-u", ".id == 13", "--jq", ".result.value", "-q"}},
		{Name: "quiet_many", Args: []string{"ws", u + "/many", "-n", "500", "--limit", "10", "-q"}},
		{Name: "quiet_closed", Args: []string{"ws", u + "/end", "-n", "0", "-q"}},
		{Name: "quiet_failed", Args: []string{"ws", u + "/bye", "-n", "2", "-q"}},
		{Name: "until_json", Args: []string{"ws", u + "/devtools/page/1", "-s", call, "-u", ".id == 1", "--json"}},
		{Name: "until_none", Args: []string{"ws", u + "/devtools/page/1", "-s", call, "-u", ".id == 2", "-n", "3"}},
		{Name: "until_timeout", Args: []string{"ws", u + "/devtools/page/1", "-s", call, "-u", ".id == 2", "-t", "2s"}},
		{Name: "listen", Args: []string{"ws", u + "/devtools/page/1", "-s", call, "-n", "0", "-t", "2s"}},
		{Name: "listen_closed", Args: []string{"ws", u + "/end", "-n", "0"}},
		{Name: "jq", Args: []string{"ws", u + "/many", "-n", "3", "--jq", ".n"}},
		{Name: "jq_not_json", Args: []string{"ws", u + "/echo", "-s", "hello", "--jq", "."}},
		{Name: "many", Args: []string{"ws", u + "/many", "-n", "500", "--limit", "10"}},
		{Name: "binary", Args: []string{"ws", u + "/binary", "-n", "2"}},
		{Name: "headers", Args: []string{"ws", u + "/headers", "-H", "X-Test: hi"}},
		{Name: "fragments", Args: []string{"ws", u + "/fragments", "-n", "2"}},
		{Name: "max_size", Args: []string{"ws", u + "/big", "--max-size", "1MB"}},
		{Name: "closed", Args: []string{"ws", u + "/bye", "-n", "2"}},
		{Name: "lost", Args: []string{"ws", u + "/lost"}},
		{Name: "bad_frame", Args: []string{"ws", u + "/masked"}},
		{Name: "no_target", Args: []string{"ws", u + "/devtools/page/gone"}},
		{Name: "forbidden", Args: []string{"ws", u + "/forbidden"}},
		{Name: "moved", Args: []string{"ws", u + "/moved"}},
		{Name: "not_websocket", Args: []string{"ws", u + "/page"}},
		{Name: "bad_handshake", Args: []string{"ws", u + "/fake"}},
		{Name: "http_url", Args: []string{"ws", "https://example.com/x"}},
		{Name: "bad_until", Args: []string{"ws", u + "/echo", "-s", "x", "-u", ".id =="}},
		{Name: "bad_jq", Args: []string{"ws", u + "/echo", "-s", "x", "--jq", ".["}},
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"check.js": "(() => {\n\treturn \"it's\" + `é`;\n})()\n", "call.json": slow, "latin1.txt": "caf\xe9"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	js := []string{"ws", u + "/echo", "--rawfile", "js=check.js"}
	cases = append(cases,
		testutil.Case{Name: "rawfile_string", Args: append(js[:4:4], "-s", `{id:1,method:"Runtime.evaluate",params:{expression:$js}}`)},
		testutil.Case{Name: "rawfile_whole", Args: append(js[:4:4], "-s", "$js", "--json")},
		testutil.Case{Name: "rawfile_wait", Args: []string{"ws", u + "/steps", "--wait", "--rawfile", "$call=call.json", "-s", "$call", "-s", shot}},
		testutil.Case{Name: "rawfile_no_send", Args: js},
		testutil.Case{Name: "rawfile_not_jq", Args: append(js[:4:4], "-s", "hello there")},
		testutil.Case{Name: "rawfile_other_name", Args: append(js[:4:4], "-s", "{a:$jss}")},
		testutil.Case{Name: "rawfile_two_values", Args: append(js[:4:4], "-s", "1,2")},
		testutil.Case{Name: "rawfile_no_value", Args: append(js[:4:4], "-s", "empty")},
		testutil.Case{Name: "rawfile_query_error", Args: append(js[:4:4], "-s", "$js|fromjson")},
		testutil.Case{Name: "rawfile_late_error", Args: append(js[:4:4], "-s", `1,error("x")`)},
		testutil.Case{Name: "rawfile_timeout", Args: append(js[:4:4], "-t", "300ms", "-s", "last(repeat(1))")},
		testutil.Case{Name: "rawfile_no_file", Args: []string{"ws", u + "/echo", "--rawfile", "js", "-s", "$js"}},
		testutil.Case{Name: "rawfile_missing", Args: []string{"ws", u + "/echo", "--rawfile", "js=gone.js", "-s", "$js"}},
		testutil.Case{Name: "rawfile_not_text", Args: []string{"ws", u + "/echo", "--rawfile", "t=latin1.txt", "-s", "$t"}},
		testutil.Case{Name: "rawfile_twice", Args: append(js[:4:4], "--rawfile", "js=call.json", "-s", "$js")},
		testutil.Case{Name: "rawfile_bad_name", Args: []string{"ws", u + "/echo", "--rawfile", "a-b=check.js", "-s", "1"}},
	)
	host := regexp.QuoteMeta(strings.TrimPrefix(u, "ws://"))
	testutil.RunGolden(t, app.Registry(), dir, cases, func(s string) string {
		return testutil.Mask(s, host, "$$HOST", `in \d[\d.]*(µs|ms|s)`, "in D", `"ms":\d+`, `"ms":0`, `\S*kx-runs\S+\.log'?`, "$$LOG")
	})
}

// Nothing is sent when a query is wrong: a message cannot be unsent.
func TestBadQueryDoesNotConnect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("connected") }))
	defer srv.Close()
	for f, q := range map[string]string{"--jq": ".[", "--until": ".[", "--wait-for": "1=.["} {
		if o := testutil.Exec(t, app.Registry(), t.TempDir(), "ws", strings.Replace(srv.URL, "http", "ws", 1), "-s", "x", f, q); o.Code != core.ExitUsage {
			t.Errorf("%s: exit %d", f, o.Code)
		}
	}
}

// What is not shown is in a file, and the hint is a call that reads it.
func TestLogHoldsTheRest(t *testing.T) {
	u := server(t)
	for _, tt := range []struct {
		args []string
		want bool
	}{
		{[]string{"/echo", "-n", "5", "-s", "a", "--timeout", "300ms"}, true},
		{[]string{"/echo", "-n", "0", "-s", "a", "--timeout", "300ms"}, false},
		{[]string{"/bye", "-n", "5"}, true},
		{[]string{"/many", "-n", "20", "--max-size", "40B"}, true},
		{[]string{"/many", "-n", "1", "--jq", "range(150000)", "--limit", "1000000"}, true},
	} {
		o := testutil.Exec(t, app.Registry(), t.TempDir(), append([]string{"ws", "--json", u + tt.args[0]}, tt.args[1:]...)...)
		if got := strings.HasPrefix(o.Stdout, `{"ok":true,"truncated":true,`); got != tt.want {
			t.Errorf("%q: truncated %t, want %t: %.200s%s", tt.args, got, tt.want, o.Stdout, o.Stderr)
		}
	}
	for n, want := range map[string]bool{"3": false, "20": true} {
		o := testutil.Exec(t, app.Registry(), t.TempDir(), "ws", u+"/many", "-n", n, "--limit", "10", "--json")
		if got := strings.HasPrefix(o.Stdout, `{"ok":true,"truncated":true,`); got != want {
			t.Errorf("%s messages with --limit 10: truncated %t, want %t: %.80s", n, got, want, o.Stdout)
		}
	}
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "ws", u+"/many", "-n", "500", "--limit", "10")
	m := regexp.MustCompile(`next: kx read '?([^ ']+)'? --lines (\d+):`).FindStringSubmatch(o.Stdout)
	if m == nil {
		t.Fatalf("no hint:\n%s", o.Stdout)
	}
	defer func() { _ = os.Remove(m[1]) }()
	r := testutil.Exec(t, app.Registry(), t.TempDir(), "read", m[1], "--lines", m[2]+":"+m[2])
	if !strings.Contains(r.Stdout, `{"n":`+m[2]+`}`) {
		t.Errorf("line %s of the log: %s", m[2], r.Stdout)
	}
	if n := strings.Count(o.Stdout, "\n"); n > 10 {
		t.Errorf("%d lines with --limit 10", n)
	}
	if strings.Contains(o.Stdout, "--offset") {
		t.Error("paging would send the messages again")
	}
}

// A message of several MB, as a screenshot is, arrives whole and is saved whole.
func TestBigMessage(t *testing.T) {
	u, dir := server(t), t.TempDir()
	o := testutil.Exec(t, app.Registry(), dir, "ws", u+"/big", "-o", "big.jsonl")
	b, err := os.ReadFile(filepath.Join(dir, "big.jsonl"))
	if err != nil || o.Code != core.ExitOK {
		t.Fatalf("exit %d, %v\n%s", o.Code, err, o.Stderr)
	}
	var v struct{ Data string }
	if err := json.Unmarshal(b, &v); err != nil || len(v.Data) != 3<<20 {
		t.Errorf("saved %d bytes, %v", len(v.Data), err)
	}
	if len(o.Stdout) > core.MaxBytes {
		t.Errorf("%d bytes shown", len(o.Stdout))
	}
	if m := regexp.MustCompile(`kx read '?([^ ']+)`).FindStringSubmatch(o.Stdout); m != nil {
		_ = os.Remove(m[1])
	}
	// The other way: a large frame from the client.
	big := strings.Repeat("y", 200_000)
	if o := testutil.Exec(t, app.Registry(), dir, "ws", u+"/echo", "-s", big, "-o", "echo.txt"); !strings.Contains(o.Stdout, "sent 1, received") {
		t.Errorf("large send: %s%s", o.Stdout, o.Stderr)
	}
}

// --out with --jq holds the results whole, and is left alone when there is
// nothing right to write.
func TestSaveResults(t *testing.T) {
	u, dir := server(t), t.TempDir()
	file := filepath.Join(dir, "f")
	run := func(want int, args ...string) string {
		t.Helper()
		o := testutil.Exec(t, app.Registry(), dir, append([]string{"ws"}, args...)...)
		if o.Code != want {
			t.Errorf("%v: exit %d, want %d\n%.500s%s", args, o.Code, want, o.Stdout, o.Stderr)
		}
		b, _ := os.ReadFile(file)
		return string(b)
	}
	if got := run(core.ExitOK, u+"/big", "--jq", ".data", "-r", "-o", "f"); got != strings.Repeat("x", 3<<20)+"\n" {
		t.Errorf("large result: %d bytes", len(got))
	}
	// Both alphabets, with and without padding: bytes, not text.
	for _, s := range []string{"AP/+gA==", "AP_-gA", "AP/+\\ngA=="} {
		if got := run(core.ExitOK, u+"/echo", "-s", `{"d":"`+s+`"}`, "--jq", ".d", "-r", "--base64", "-o", "f"); got != "\x00\xff\xfe\x80" {
			t.Errorf("%s: %q", s, got)
		}
	}
	for want, msg := range map[int]string{core.ExitNoMatch: `{"error":1}`, core.ExitPrecondition: `{"d":"no!"}`} {
		if got := run(want, u+"/echo", "-s", msg, "--jq", ".d", "--base64", "-o", "f"); got != "\x00\xff\xfe\x80" {
			t.Errorf("%s: the file changed: %q", msg, got)
		}
	}
}

// A query that takes too long ends, and the messages are shown all the same:
// asking again would send them again.
func TestSlowQuery(t *testing.T) {
	start := time.Now()
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "ws", server(t)+"/echo", "-s", "7", "-t", "1s", "--jq", "[range(1e12)] | length")
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %s", d)
	}
	if o.Code != core.ExitFailed || !strings.Contains(o.Stdout, "\n7\n") || !strings.Contains(o.Stdout, "query timed out after 5s") {
		t.Errorf("exit %d: %s%s", o.Code, o.Stdout, o.Stderr)
	}
}

// Answers that cannot be saved are still shown.
func TestNotSaved(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	o := testutil.Exec(t, app.Registry(), dir, "ws", server(t)+"/echo", "-s", "hello", "-o", "file/x")
	if o.Code != core.ExitNotFound || !strings.Contains(o.Stdout, "\nhello\n") || !strings.Contains(o.Stdout, "not saved") {
		t.Errorf("exit %d: %s%s", o.Code, o.Stdout, o.Stderr)
	}
}

// A server that never answers the handshake or the close does not hold kx.
func TestSilentServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	start := time.Now()
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "ws", "ws://"+ln.Addr().String(), "-t", "200ms")
	if o.Code != core.ExitTimeout {
		t.Errorf("exit %d: %s", o.Code, o.Stderr)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
}

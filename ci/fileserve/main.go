// SPDX-License-Identifier: Apache-2.0

// Command fileserve serves a directory over HTTP on localhost, so CI can run
// install.sh and install.ps1 against freshly built archives:
//
//	go run ./ci/fileserve -addr 127.0.0.1:8765 dist
//
// It prints "serving <dir> on http://<addr>" once it is listening, and runs
// until it is killed. Under /flaky/ it serves the same files, but drops the
// connection for every request in the 3 seconds after the first request for
// each one, so the installers' retries can be tested. It counts time, not
// requests: .NET Framework (Windows PowerShell 5.1) silently repeats a dropped
// request, more or less often depending on reused connections, and those
// repeats come within milliseconds.
package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8765", "address to listen on")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: go run ./ci/fileserve [-addr host:port] <dir>")
		os.Exit(2)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fileserve:", err)
		os.Exit(1)
	}
	fmt.Printf("serving %s on http://%s\n", flag.Arg(0), ln.Addr())
	srv := &http.Server{Handler: handler(flag.Arg(0)), ReadHeaderTimeout: 10 * time.Second}
	if err := srv.Serve(ln); err != nil {
		fmt.Fprintln(os.Stderr, "fileserve:", err)
		os.Exit(1)
	}
}

func handler(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	var mu sync.Mutex
	first := map[string]time.Time{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, flaky := strings.CutPrefix(r.URL.Path, "/flaky")
		if flaky {
			mu.Lock()
			if _, ok := first[path]; !ok {
				first[path] = time.Now()
			}
			drop := time.Since(first[path]) < 3*time.Second
			mu.Unlock()
			if drop {
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, err := hj.Hijack(); err == nil {
						_ = conn.Close() // the client sees the connection reset
						return
					}
				}
			}
			r.URL.Path = path
		}
		files.ServeHTTP(w, r)
	})
}

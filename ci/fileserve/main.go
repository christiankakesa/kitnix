// SPDX-License-Identifier: Apache-2.0

// Command fileserve serves a directory over HTTP on localhost, so CI can run
// install.sh and install.ps1 against freshly built archives:
//
//	go run ./ci/fileserve -addr 127.0.0.1:8765 dist
//
// It prints "serving <dir> on http://<addr>" once it is listening, and runs
// until it is killed.
package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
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
	srv := &http.Server{Handler: http.FileServer(http.Dir(flag.Arg(0))), ReadHeaderTimeout: 10 * time.Second}
	if err := srv.Serve(ln); err != nil {
		fmt.Fprintln(os.Stderr, "fileserve:", err)
		os.Exit(1)
	}
}

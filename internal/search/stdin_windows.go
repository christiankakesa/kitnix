// SPDX-License-Identifier: Apache-2.0

package search

import (
	"os"
	"syscall"
	"time"
	"unsafe"
)

var peekNamedPipe = syscall.NewLazyDLL("kernel32.dll").NewProc("PeekNamedPipe")

// givesText reports whether f, the standard input, is there to be read: a file,
// or a pipe with something in it. Agents often leave a pipe there that stays
// empty. Windows lets a question about a pipe wait while another program reads
// from it, maybe forever (go.dev/issue/75949): no answer in time is a no.
func givesText(f *os.File) bool {
	answer := make(chan bool, 1)
	go func() { // no guard: it only asks the system
		answer <- hasText(f)
	}()
	select {
	case yes := <-answer:
		return yes
	case <-time.After(100 * time.Millisecond):
		return false // the goroutine ends with kx, which has its result
	}
}

func hasText(f *os.File) bool {
	st, err := f.Stat()
	if err != nil || st.Mode().IsRegular() {
		return err == nil
	}
	if st.Mode()&os.ModeNamedPipe == 0 {
		return false
	}
	var waiting uint32
	ok, _, _ := peekNamedPipe.Call(f.Fd(), 0, 0, 0, uintptr(unsafe.Pointer(&waiting)), 0)
	return ok != 0 && waiting > 0
}

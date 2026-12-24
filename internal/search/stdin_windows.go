// SPDX-License-Identifier: Apache-2.0

package search

import (
	"os"
	"syscall"
	"unsafe"
)

var peekNamedPipe = syscall.NewLazyDLL("kernel32.dll").NewProc("PeekNamedPipe")

// givesText reports whether f, the standard input, is there to be read: a file,
// or a pipe with something in it. Agents often leave a pipe there that stays
// empty.
func givesText(f *os.File) bool {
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

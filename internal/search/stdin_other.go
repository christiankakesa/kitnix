// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package search

import "os"

// givesText reports whether f, the standard input, is there to be read: a shell
// redirects it to a pipe or a file. Agents leave it empty, closed, or a socket.
func givesText(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && (st.Mode().IsRegular() || st.Mode()&os.ModeNamedPipe != 0)
}

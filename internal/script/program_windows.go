// SPDX-License-Identifier: Apache-2.0

package script

import (
	"os"
	"syscall"
	"unsafe"
)

var queryImageName = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")

// thisProgram is the file this process runs from. An update renames it, as
// Windows does not let it be replaced, and os.Executable goes on giving the name
// it had at the start, which is another version by then.
func thisProgram() (string, error) {
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return "", err
	}
	name := make([]uint16, 32768) // the longest path there is
	size := uint32(len(name))
	if ok, _, _ := queryImageName.Call(uintptr(self), 0, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&size))); ok == 0 {
		return os.Executable()
	}
	return syscall.UTF16ToString(name[:size]), nil
}

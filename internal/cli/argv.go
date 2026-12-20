// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Args returns the arguments of this process, without the program name.
func Args() []string {
	exe, _ := os.Executable()
	return dropOwnPath(runtime.GOOS, exe, os.Args[1:])
}

// dropOwnPath removes a first argument that is the path of kx itself. On
// Windows, an antivirus that holds a new kx.exe for a scan (seen with AVG)
// starts it afterwards as `kx.exe C:\...\kx.exe help`. No kx command is a
// full path, so nothing else can be meant.
func dropOwnPath(goos, exe string, args []string) []string {
	if goos != "windows" || exe == "" || len(args) == 0 {
		return args
	}
	if strings.EqualFold(filepath.Clean(args[0]), filepath.Clean(exe)) {
		return args[1:]
	}
	return args
}

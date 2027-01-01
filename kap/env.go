// SPDX-License-Identifier: Apache-2.0

package kap

import (
	"os"
	"runtime"
	"slices"
	"strings"
)

// The variables of DefaultEnv. None of them is for a secret.
var (
	envNames = strings.Fields(`PATH HOME USER SHELL LANG LC_ALL TZ TERM TMPDIR
		KX_FFMPEG KX_FFPROBE KX_WHISPER KX_WHISPER_MODEL`)
	// What programs need to start, and to find their folders.
	windowsNames = strings.Fields(`SYSTEMROOT SYSTEMDRIVE WINDIR COMSPEC PATHEXT OS NUMBER_OF_PROCESSORS PROCESSOR_ARCHITECTURE
		USERNAME USERPROFILE HOMEDRIVE HOMEPATH APPDATA LOCALAPPDATA TEMP TMP PUBLIC ALLUSERSPROFILE PROGRAMDATA
		PROGRAMFILES PROGRAMFILES(X86) PROGRAMW6432 COMMONPROGRAMFILES COMMONPROGRAMFILES(X86) COMMONPROGRAMW6432`)
)

// DefaultEnv is what the programs of a Box get if Options.Env is nil: of the environment of this
// process, the variables that most programs need, such as PATH, HOME, LANG and TMPDIR, and those that
// name ffmpeg, ffprobe and whisper.cpp for kap. The rest is not handed on, since it can have
// secrets in it, such as the keys of the host: also SSH_AUTH_SOCK, without which git push over SSH
// fails, JAVA_HOME, and the proxies, whose addresses can have a password. A host adds what it wants:
//
//	kap.Options{Env: append(kap.DefaultEnv(), "JAVA_HOME="+jdk)}
//
// This does not hide them from a program that looks for them, as it runs as the same user. On Linux it
// can read the environment that this process was started with, in /proc, and on Windows the one that it
// has now, in its memory. So a secret that no program may see must not be in there.
func DefaultEnv() []string {
	env := []string{} // never nil, which means something else in Options
	for _, kv := range os.Environ() {
		if name, _, ok := strings.Cut(kv, "="); ok && byDefault(name) {
			env = append(env, kv)
		}
	}
	return env
}

func byDefault(name string) bool {
	if runtime.GOOS != "windows" {
		return slices.Contains(envNames, name)
	}
	name = strings.ToUpper(name)
	return slices.Contains(envNames, name) || slices.Contains(windowsNames, name)
}

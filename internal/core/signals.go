// SPDX-License-Identifier: Apache-2.0

package core

import (
	"os"
	"os/signal"
	"syscall"
)

// StopSignals are the signals that end kx as Ctrl-C does: a kill and a closed
// terminal, too. SIGHUP stays ignored if it is, as under nohup.
func StopSignals() []os.Signal {
	s := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		s = append(s, syscall.SIGHUP)
	}
	return s
}

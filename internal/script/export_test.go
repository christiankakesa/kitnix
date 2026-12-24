// SPDX-License-Identifier: Apache-2.0

package script

// SetIsolated switches child processes on or off for a test.
func SetIsolated(on bool) { isolated = on }

// SetProgram makes eval start another program for its scripts; "" is this one.
func SetProgram(path string) {
	program = thisProgram
	if path != "" {
		program = func() (string, error) { return path, nil }
	}
}

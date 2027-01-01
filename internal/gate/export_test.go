// SPDX-License-Identifier: Apache-2.0

package gate

// Len is how many logs are remembered.
func (l *Logs) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.made)
}

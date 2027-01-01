// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// TempLogAge is how long a log of TempLog is kept.
const TempLogAge = 7 * 24 * time.Hour

const tempLogTime = "20060102-150405"

// tempLogName matches the names TempLog gives, with their time.
var tempLogName = regexp.MustCompile(`^(?:run|ws)-(\d{8}-\d{6})-\d+\.log$`)

// TempLog creates a log file for the user to read later, in a folder for such files below
// temp, the temporary folder; kind, "run" or "ws", starts its name. That folder is private, and the
// temporary folder is shared by all users on Unix: whoever comes second gets a
// folder with the user's number. Logs older than TempLogAge are removed.
func TempLog(temp, kind string) (*os.File, error) {
	var first error
	names := []string{"kx-runs"}
	if id := os.Getuid(); id >= 0 { // -1 on Windows, where the folder is the user's own
		names = append(names, "kx-runs-"+strconv.Itoa(id))
	}
	for _, name := range names {
		dir := filepath.Join(temp, name)
		_ = os.MkdirAll(dir, 0o700)
		f, err := LogIn(dir, kind)
		if err == nil {
			return f, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

// LogIn is TempLog for a folder that is there, and has the logs itself.
func LogIn(dir, kind string) (*os.File, error) {
	now := time.Now()
	f, err := os.CreateTemp(dir, kind+"-"+now.Format(tempLogTime)+"-*.log")
	if err != nil {
		return nil, err
	}
	removeOldLogs(dir, now.Add(-TempLogAge))
	return f, nil
}

// removeOldLogs removes the logs of TempLog in dir that were started and last
// written before limit. Anything else there is not kx's. A log that cannot be
// removed is left for the next time: it must not fail the command.
func removeOldLogs(dir string, limit time.Time) {
	entries, _ := os.ReadDir(dir) // what could be read, on an error
	for _, e := range entries {
		m := tempLogName.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		// The name spares a look at every recent file.
		if t, err := time.ParseInLocation(tempLogTime, m[1], time.Local); err != nil || !t.Before(limit) {
			continue
		}
		if st, err := e.Info(); err == nil && st.ModTime().Before(limit) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// SPDX-License-Identifier: Apache-2.0

package core

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Error is the only error type commands should return to the user. It carries
// a stable exit code and a hint telling the agent what to do next.
type Error struct {
	Code int
	Msg  string
	Next string // what to do next; may be empty
	Err  error  // wrapped cause, not shown

	less *string // of TimeErr
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Unwrap() error { return e.Err }

// Kind is a stable machine name for the exit code ("usage", "not_found", …).
func (e *Error) Kind() string { return kindOf(e.Code) }

// Errf builds an Error with an exit code, a next-step hint and a message.
func Errf(code int, next, format string, args ...any) *Error { // any-ok: as fmt.Sprintf
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...), Next: next}
}

// TimeErr is Errf for a command whose --timeout is over. less says how it can need less time, or is
// empty. It takes the place of next if the time was not that of the command but of the whole call, of
// which the model knows nothing: then more of --timeout does not help.
func TimeErr(next, less, format string, args ...any) *Error { // any-ok: as fmt.Sprintf
	return &Error{Code: ExitTimeout, Msg: fmt.Sprintf(format, args...), Next: next, less: &less}
}

// UsageErr is a usage error (exit 2).
func UsageErr(next, format string, args ...any) *Error { // any-ok: as fmt.Sprintf
	return Errf(ExitUsage, next, format, args...)
}

// PathErr turns an I/O error on path into a user-facing Error with the right code.
func PathErr(path string, err error) *Error {
	var pe *fs.PathError
	var size *fsx.SizeError
	var missing *gate.Missing
	osPath := ""
	var names func() []string
	if errors.As(err, &missing) {
		names = missing.Names
	}
	if errors.As(err, &pe) {
		err, osPath = pe.Err, pe.Path
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		next := "check the path; kx tree shows what exists"
		if lostBackslashes(path) {
			next = "a bash-like shell removes the backslashes of a Windows path; write it with /, as in C:/dir/file, or use a relative path"
		} else if strings.HasPrefix(path, "[") && strings.HasSuffix(path, "]") {
			next = "pass the path without the brackets, or a list as [\"a\", \"b\"]; kx tree shows what exists"
		} else if near := nearPaths(path, osPath, names); len(near) > 0 {
			next = "did you mean " + strings.Join(near, " or ") + "? kx tree shows what exists"
		}
		return &Error{Code: ExitNotFound, Msg: path + ": no such file or directory", Next: next, Err: err}
	case errors.Is(err, fs.ErrPermission):
		return &Error{Code: ExitNotFound, Msg: path + ": permission denied",
			Next: "check file permissions", Err: err}
	case errors.Is(err, gate.ErrRefused):
		return &Error{Code: ExitPrecondition, Msg: path + ": " + err.Error(), Next: "name the file itself in a call", Err: err}
	case errors.Is(err, fsx.ErrTooFar):
		return &Error{Code: ExitPrecondition, Msg: path + ": " + err.Error(),
			Next: "its links go a long way round; write the path without them", Err: err}
	case errors.Is(err, fsx.ErrSpecial):
		return &Error{Code: ExitPrecondition, Msg: path + " is " + err.Error(),
			Next: "copy what it gives to a file first", Err: err}
	case errors.As(err, &size):
		return &Error{Code: ExitLimit, Msg: path + " is " + err.Error(), Err: err}
	default:
		return &Error{Code: ExitNotFound, Msg: path + ": " + err.Error(), Err: err}
	}
}

// lostBackslashes reports whether path looks like a Windows path whose
// separators were eaten by a shell: C:\Users\me unquoted in bash arrives as
// C:Usersme.
func lostBackslashes(path string) bool {
	if len(path) < 3 || path[1] != ':' || strings.ContainsAny(path, `/\`) {
		return false
	}
	drive := path[0] | 0x20 // lower case
	return drive >= 'a' && drive <= 'z'
}

// AsError converts any error into an *Error. Unknown errors are internal (exit 10).
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{Code: ExitInternal, Msg: err.Error(),
		Next: "this is a kx bug; rerun with the same arguments and report it", Err: err}
}

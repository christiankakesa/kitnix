// SPDX-License-Identifier: Apache-2.0

package core

// Exit codes are a stable, documented contract. Never renumber them.
const (
	ExitOK           = 0  // success
	ExitNoMatch      = 1  // ran fine, nothing found
	ExitUsage        = 2  // bad flag, bad argument, bad regex, bad range
	ExitNotFound     = 3  // input file, directory or program not found or unreadable
	ExitPrecondition = 4  // precondition failed (edit: old text missing or not unique)
	ExitToolMissing  = 5  // external tool missing (ffmpeg, whisper.cpp)
	ExitTimeout      = 6  // timeout
	ExitFailed       = 7  // child process or script failed
	ExitLimit        = 8  // size limit hit
	ExitInternal     = 10 // internal error: a kx bug
)

// ExitCodeTable is printed by `kx help exit-codes`.
var ExitCodeTable = []string{
	"0   success",
	"1   nothing found (search, symbols, json/yaml/csv query: no result)",
	"2   usage error: bad flag, argument, regex or range",
	"3   input not found or unreadable",
	"4   precondition failed (edit: --old missing or not unique; invalid JSON/YAML/CSV; binary file or body)",
	"5   external tool missing (see kx doctor)",
	"6   timeout",
	"7   child process, script or jq query failed; HTTP status >= 400; WebSocket refused or closed early",
	"8   size limit hit",
	"10  internal error (a kx bug: please report it)",
}

func kindOf(code int) string {
	switch code {
	case ExitNoMatch:
		return "no_match"
	case ExitUsage:
		return "usage"
	case ExitNotFound:
		return "not_found"
	case ExitPrecondition:
		return "precondition"
	case ExitToolMissing:
		return "tool_missing"
	case ExitTimeout:
		return "timeout"
	case ExitFailed:
		return "failed"
	case ExitLimit:
		return "limit"
	default:
		return "internal"
	}
}

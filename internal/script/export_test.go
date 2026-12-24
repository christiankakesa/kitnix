// SPDX-License-Identifier: Apache-2.0

package script

import "github.com/christiankakesa/kitnix/internal/core"

// SetIsolated switches child processes on or off for a test.
func SetIsolated(on bool) { isolated = on }

// EndKinds are the ways a script can end, as one kx tells another.
var EndKinds = []endKind{endWell, endTimeout, endExit, endPanic, endBadCode, endError, endCrash}

// Failure is the result of a script that ended this way.
func Failure(kind string) (*core.Result, error) {
	return failure(&core.Result{}, "", ending{Kind: endKind(kind)})
}

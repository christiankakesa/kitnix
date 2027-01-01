// SPDX-License-Identifier: Apache-2.0

// Package aspect lets the packages below kap make a kap.Aspect. Package kap cannot
// export how to do it: its public names would then have internal types.
package aspect

import "github.com/christiankakesa/kitnix/internal/core"

// New returns the kap.Aspect with these commands. Package kap sets it, and whoever
// uses it imports kap.
var New func(commands ...*core.Command) any // any-ok: a kap.Aspect, which this package cannot name

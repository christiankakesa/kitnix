// SPDX-License-Identifier: Apache-2.0

// Package symbols has the tool symbols: the outline of source code, such as its functions
// and types. It is apart from package files, since its grammars are the larger part of a
// program that has both.
//
// The library that parses the code reads some environment variables of the process, for
// its own tests. One of them, GOTREESITTER_GRAMMARGEN_BLOB_DIR, names a folder of grammars that it
// then opens, and no Check is asked. A call cannot set it.
package symbols

import (
	"github.com/christiankakesa/kitnix/internal/aspect"
	"github.com/christiankakesa/kitnix/internal/symbols"
	"github.com/christiankakesa/kitnix/kap"
)

// All returns symbols.
func All() kap.Aspect { return aspect.New(symbols.Command()).(kap.Aspect) }

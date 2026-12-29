// SPDX-License-Identifier: Apache-2.0

// Package blood is the tree-sitter grammar of the Blood language
// (https://github.com/anomalyco/blood), which gotreesitter does not ship.
//
// The parse tables (blood.bin, lexstates_gen.go) and the scanner come from
// https://github.com/anomalyco/tree-sitter-blood, MIT, Copyright (c) 2026
// Anomaly (see LICENSE). `make blood-grammar` rebuilds the tables from the
// commit pinned in ci/blood-grammar.sh.
package blood

import (
	_ "embed"
	"fmt"
	"sync"

	ts "github.com/odvcencio/gotreesitter"
)

//go:embed blood.bin
var blob []byte

var load = sync.OnceValue(func() *ts.Language {
	l, err := ts.LoadLanguage(blob)
	if err != nil {
		panic(fmt.Sprintf("kx bug: Blood grammar: %v", err))
	}
	l.ExternalScanner = scanner{symbols: l.ExternalSymbols}
	l.ExternalLexStates = externalLexStates
	return l
})

// Language returns the grammar, loaded on first use.
func Language() *ts.Language { return load() }
